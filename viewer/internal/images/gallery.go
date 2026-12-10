package images

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"strings"
)

type GalleryImage struct {
	ID        string `json:"id"`
	SourceURL string `json:"source_url"`
	URL       string `json:"processed_image_url,omitempty"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	objectKey string
}

type productImageSet struct {
	title    string
	primary  string
	identity ProductIdentity
	gallery  []GalleryImage
}

var decorativeImagePath = regexp.MustCompile(`(?i)(^|[/_\-.])(icons?|logos?|banners?|avatar|sprite|pixel|placeholder)([/_\-.]|$)|\.svg$`)

func productGallerySources(pageURL, primary, title string, data []byte) []string {
	var details productImageDetails
	_ = json.Unmarshal(data, &details)
	base, _ := url.Parse(pageURL)
	normalize := func(value string) string {
		value = strings.TrimSpace(value)
		if localImageRE.MatchString(value) {
			return value
		}
		if remote := resolveProductImageURL(base, value); remote != nil && !decorativeImagePath.MatchString(remote.Path) {
			return remote.String()
		}
		return ""
	}

	first := normalize(productImageSource(pageURL, primary, data))
	heading := strings.Join(strings.Fields(strings.ToLower(details.Metadata.MainHeading)), " ")
	title = strings.Join(strings.Fields(strings.ToLower(title)), " ")
	ordered := make([]string, 0)
	seen := make(map[string]bool)
	add := func(value string) {
		if source := normalize(value); source != "" && !seen[source] {
			seen[source] = true
			ordered = append(ordered, source)
		}
	}
	add(first)

	if details.Metadata.SourceFormat == "products.jsonl" {
		// Local copies can also appear in the explicit list under their remote URL.
		remoteNames := make(map[string]bool)
		for _, value := range details.ImageURLs {
			if remote := resolveProductImageURL(base, value); remote != nil {
				remoteNames[strings.ToLower(path.Base(remote.Path))] = true
			}
		}
		for _, value := range details.ImageURLs {
			if localImageRE.MatchString(value) && remoteNames[strings.ToLower(path.Base(value))] {
				continue
			}
			add(value)
		}
		return ordered
	}
	// Page-wide imageUrls also contains recommendations and site UI graphics.
	// Inline captions tie the gallery photos to this product's heading.
	for _, image := range details.Metadata.InlineImages {
		alt := strings.Join(strings.Fields(strings.ToLower(image.Alt)), " ")
		if alt != "" && (alt == title || alt == heading) {
			add(image.URL)
		}
	}
	return ordered
}

func galleryImageID(sourceURL string) string {
	hash := sha256.Sum256([]byte(sourceURL))
	return hex.EncodeToString(hash[:12])
}

func (service *Service) productImageSet(ctx context.Context, db *sql.DB, site string, id int64) (productImageSet, error) {
	var product productImageSet
	err := db.QueryRowContext(ctx, `SELECT COALESCE(title,''),COALESCE(image,''),COALESCE(url,''),COALESCE(cid,'')
		FROM content WHERE id=? AND kind='product' AND visible=1`, id).
		Scan(&product.title, &product.primary, &product.identity.PageURL, &product.identity.ContentID)
	if err != nil {
		return product, err
	}
	sources := productGallerySources(product.identity.PageURL, product.primary, product.title, productImageData(ctx, db, id))
	if len(sources) == 0 {
		return product, nil
	}
	store, err := service.imageResults()
	if err != nil {
		return product, err
	}
	rows, err := store.QueryContext(ctx, `SELECT source_url,minio_url,object_key,status,error FROM processed_product_gallery
		WHERE site=? AND page_url=? AND source_content_id=?`, site, product.identity.PageURL, product.identity.ContentID)
	if err != nil {
		return product, err
	}
	saved := make(map[string]GalleryImage)
	for rows.Next() {
		var image GalleryImage
		if err := rows.Scan(&image.SourceURL, &image.URL, &image.objectKey, &image.Status, &image.Error); err != nil {
			rows.Close()
			return product, err
		}
		saved[image.SourceURL] = image
	}
	if err := rows.Close(); err != nil {
		return product, err
	}
	if err := rows.Err(); err != nil {
		return product, err
	}
	for _, sourceURL := range sources {
		image, ok := saved[sourceURL]
		if !ok {
			image = GalleryImage{SourceURL: sourceURL, Status: "pending"}
		}
		image.ID = galleryImageID(sourceURL)
		product.gallery = append(product.gallery, image)
	}
	if product.gallery[0].Status != "ready" {
		ref, err := productImageRow(ctx, db, id)
		if err != nil {
			return product, err
		}
		primary := &product.gallery[0]
		if ref.url == "" || ref.key == "" {
			var legacy productImageRef
			err := store.QueryRowContext(ctx, `SELECT source_url,minio_url,object_key FROM processed_images
				WHERE site=? AND content_id=?`, site, id).Scan(&legacy.source, &legacy.url, &legacy.key)
			if err != nil && err != sql.ErrNoRows {
				return product, err
			}
			if err == nil && legacy.key != "" && (legacy.source == primary.SourceURL || legacy.source == product.primary) {
				ref = legacy
			}
		}
		if ref.url != "" && ref.source != "" && (ref.source == primary.SourceURL || ref.source == product.primary) {
			primary.Status, primary.URL, primary.objectKey = "ready", ref.url, ref.key
		}
	}
	return product, nil
}

func (service *Service) ProductGallery(ctx context.Context, site string, id int64) ([]GalleryImage, error) {
	db, _, err := service.sources.Open(site)
	if err != nil {
		return nil, err
	}
	product, err := service.productImageSet(ctx, db, site, id)
	return product.gallery, err
}

func (service *Service) saveGalleryImage(ctx context.Context, site string, identity ProductIdentity, image GalleryImage) error {
	db, err := service.imageResults()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO processed_product_gallery
		(site,page_url,source_content_id,source_url,minio_url,object_key,status,error)
		VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(site,page_url,source_content_id,source_url) DO UPDATE
		SET minio_url=excluded.minio_url,object_key=excluded.object_key,status=excluded.status,error=excluded.error
		WHERE processed_product_gallery.status<>'ready'`,
		site, identity.PageURL, identity.ContentID, image.SourceURL, image.URL, image.objectKey, image.Status, image.Error)
	return err
}
