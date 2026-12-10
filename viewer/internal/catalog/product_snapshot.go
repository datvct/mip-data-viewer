package catalog

import "encoding/json"

type catalogProductSnapshot struct {
	Product catalogOriginalProduct `json:"product"`
	Source  catalogProductSource   `json:"source"`

	sourceRecord M // Stored locally apart from the snapshot sent to n8n.
}

type catalogOriginalProduct struct {
	Title               string            `json:"title"`
	SKU                 string            `json:"sku"`
	Brand               string            `json:"brand"`
	Category            string            `json:"category"`
	WebsiteCategoryPath []websiteCategory `json:"website_category_path"`
	Description         string            `json:"description"`
	Specs               []catalogSpec     `json:"specifications"`
	Price               any               `json:"price"`
	PriceRaw            string            `json:"price_raw"`
	Currency            string            `json:"currency"`
	ImageURL            string            `json:"image_url"`
	ImageURLs           []string          `json:"image_urls"`
	Documents           []string          `json:"document_urls"`
}

type catalogProductSource struct {
	Site        string `json:"site"`
	Kind        string `json:"kind"`
	ID          int64  `json:"id"`
	ContentID   string `json:"content_id"`
	URL         string `json:"url"`
	Revision    string `json:"revision"`
	CrawledAt   string `json:"crawled_at"`
	Language    string `json:"language"`
	StoredImage string `json:"stored_image"`
}

type catalogSourceBody struct {
	Description string   `json:"description"`
	Body        string   `json:"body"`
	ImageURLs   []string `json:"imageUrls"`
	Crawler     struct {
		PrimaryImage string `json:"catalogImageUrl"`
	} `json:"crawler"`
	Metadata struct {
		DocumentURLs []string `json:"documentUrls"`
		InlineImages []struct {
			URL string `json:"url"`
		} `json:"inlineImages"`
	} `json:"metadata"`
}

func productSnapshot(site string, item catalogWorkItem, record M, body catalogSourceBody, description string, specs []catalogSpec) catalogProductSnapshot {
	text := func(key string) string {
		value, _ := record[key].(string)
		return value
	}
	primary := body.Crawler.PrimaryImage
	if primary == "" {
		primary = text("image")
	}
	categoryPath := normalizeWebsiteCategory(text("category"))
	imageURLs := append([]string{}, body.ImageURLs...)
	for _, image := range body.Metadata.InlineImages {
		if image.URL != "" {
			imageURLs = append(imageURLs, image.URL)
		}
	}
	return catalogProductSnapshot{
		Product: catalogOriginalProduct{
			Title: text("title"), SKU: text("sku"), Brand: text("brand"), Category: text("category"),
			WebsiteCategoryPath: append([]websiteCategory{}, categoryPath...),
			Description:         description, Specs: specs, Price: record["price"], PriceRaw: text("price_raw"), Currency: text("currency"),
			ImageURL: primary, ImageURLs: imageURLs, Documents: normalizeDocumentURLs(item.SourceURL, body.Metadata.DocumentURLs),
		},
		Source: catalogProductSource{
			Site: site, Kind: text("kind"), ID: item.SourceID, ContentID: item.ContentID, URL: item.SourceURL, Revision: item.Revision,
			CrawledAt: text("crawled_at"), Language: text("lang"), StoredImage: text("image"),
		},
	}
}

func snapshotJSON(snapshot *catalogProductSnapshot) (string, error) {
	if snapshot == nil {
		return "", nil
	}
	body, err := json.Marshal(snapshot)
	return string(body), err
}
