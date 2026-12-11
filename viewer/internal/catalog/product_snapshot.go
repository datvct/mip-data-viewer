package catalog

import "encoding/json"

type catalogProductSnapshot struct {
	Product catalogOriginalProduct `json:"product"`
	Source  catalogProductSource   `json:"source"`

	sourceRecord M // Stored locally apart from the snapshot sent to n8n.
}

type catalogOriginalProduct struct {
	Title               string                 `json:"title"`
	SKU                 string                 `json:"sku"`
	Brand               string                 `json:"brand"`
	Category            string                 `json:"category"`
	WebsiteCategoryPath []websiteCategory      `json:"website_category_path"`
	Description         string                 `json:"description"`
	Specs               []catalogSpec          `json:"specifications"`
	Details             []catalogProductDetail `json:"details,omitempty"`
	Price               any                    `json:"price"`
	PriceRaw            string                 `json:"price_raw"`
	Currency            string                 `json:"currency"`
	ImageURL            string                 `json:"image_url"`
	ImageURLs           []string               `json:"image_urls"`
	Documents           []string               `json:"document_urls"`
	SourceParts         []catalogSourceParts   `json:"source_parts,omitempty"`

	ManufacturerCandidateURLs []string `json:"manufacturer_candidate_urls,omitempty"`
}

func (product catalogOriginalProduct) productDetails() []catalogProductDetail {
	if product.Details != nil {
		return product.Details
	}
	return sourceProductDetails(product.Specs, catalogSpec{Name: "Thương hiệu", Value: product.Brand})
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
	catalogSourceParts
	catalogSourceDetailFields
	Crawler struct {
		PrimaryImage string `json:"catalogImageUrl"`
	} `json:"crawler"`
	Metadata struct {
		DocumentURLs []string             `json:"documentUrls"`
		Markdown     string               `json:"markdown"`
		Tables       []catalogSourceTable `json:"tables"`
		catalogSourceParts
		catalogSourceDetailFields
		Product      catalogSourceProductFields `json:"product"`
		Record       catalogSourceProductFields `json:"record"`
		InlineImages []struct {
			URL string `json:"url"`
		} `json:"inlineImages"`
	} `json:"metadata"`
}

type catalogSourceProductFields struct {
	catalogSourceParts
	catalogSourceDetailFields
}

type catalogSourceParts struct {
	Parts       json.RawMessage `json:"parts,omitempty"`
	Components  json.RawMessage `json:"components,omitempty"`
	Accessories json.RawMessage `json:"accessories,omitempty"`
}

func (body catalogSourceBody) sourceParts() []catalogSourceParts {
	groups := []catalogSourceParts{}
	for _, parts := range []catalogSourceParts{body.catalogSourceParts, body.Metadata.catalogSourceParts, body.Metadata.Product.catalogSourceParts, body.Metadata.Record.catalogSourceParts} {
		if len(parts.Parts)+len(parts.Components)+len(parts.Accessories) > 0 {
			groups = append(groups, parts)
		}
	}
	return groups
}

func sourcePartsJSON(groups []catalogSourceParts) string {
	encoded, _ := json.Marshal(append([]catalogSourceParts{}, groups...))
	return string(encoded)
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
	candidateURLs, _ := record["manufacturer_candidate_urls"].([]string)
	return catalogProductSnapshot{
		Product: catalogOriginalProduct{
			Title: text("title"), SKU: text("sku"), Brand: text("brand"), Category: text("category"),
			WebsiteCategoryPath: append([]websiteCategory{}, categoryPath...),
			Description:         description, Specs: specs, Price: record["price"], PriceRaw: text("price_raw"), Currency: text("currency"),
			Details:  body.productDetails(specs, text("brand")),
			ImageURL: primary, ImageURLs: imageURLs, Documents: body.documentURLs(item.SourceURL),
			SourceParts: body.sourceParts(),

			ManufacturerCandidateURLs: candidateURLs,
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
