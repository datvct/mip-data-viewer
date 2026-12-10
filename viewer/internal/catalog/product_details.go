package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

type catalogProductDetail struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

func sourceProductDetails(specs []catalogSpec, fields ...catalogSpec) []catalogProductDetail {
	details := make([]catalogProductDetail, 0)
	seen := make(map[catalogProductDetail]bool)
	for _, spec := range append(append([]catalogSpec{}, specs...), fields...) {
		label := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(spec.Name), ":："))
		var key string
		switch strings.ToLower(label) {
		case "model", "model sản phẩm", "mã model", "model number", "mã kiểu máy":
			key = "model"
		case "xuất xứ", "nước sản xuất", "country of origin", "origin", "made in":
			key = "origin"
		case "hãng", "hãng sản xuất", "nhà sản xuất", "thương hiệu", "manufacturer", "brand":
			key = "manufacturer"
		case "bảo hành", "thời gian bảo hành", "chính sách bảo hành", "điều kiện bảo hành", "warranty", "warranty period", "warranty terms":
			key = "warranty"
		}
		if key == "" || strings.TrimSpace(spec.Value) == "" {
			continue
		}
		value := strings.TrimSpace(spec.Value)
		if key == "manufacturer" {
			switch strings.ToLower(value) {
			case "hãng khác", "khác", "other", "unknown", "n/a":
				continue
			}
		}
		identity := catalogProductDetail{Key: key, Value: value}
		if !seen[identity] {
			seen[identity] = true
			detail := catalogProductDetail{Key: key, Name: spec.Name, Value: spec.Value}
			details = append(details, detail)
		}
	}
	return details
}

func sourceProductDetailsJSON(details []catalogProductDetail) string {
	body, _ := json.Marshal(append([]catalogProductDetail{}, details...))
	return string(body)
}

type catalogSourceDetailFields struct {
	Brand               string          `json:"brand"`
	Manufacturer        string          `json:"manufacturer"`
	Model               string          `json:"model"`
	ModelCode           string          `json:"model_code"`
	Origin              string          `json:"origin"`
	Country             string          `json:"countryOfOrigin"`
	CountrySnake        string          `json:"country_of_origin"`
	Warranty            json.RawMessage `json:"warranty"`
	WarrantyPeriod      string          `json:"warrantyPeriod"`
	WarrantyPeriodSnake string          `json:"warranty_period"`
	WarrantyTerms       string          `json:"warrantyTerms"`
	WarrantyTermsSnake  string          `json:"warranty_terms"`
	WarrantyMonths      json.RawMessage `json:"warrantyMonths"`
	WarrantyMonthsSnake json.RawMessage `json:"warranty_months"`
}

func (body catalogSourceBody) productDetails(specs []catalogSpec, brand string) []catalogProductDetail {
	var fields []catalogSpec
	for _, source := range []catalogSourceDetailFields{body.catalogSourceDetailFields, body.Metadata.catalogSourceDetailFields,
		body.Metadata.Product.catalogSourceDetailFields, body.Metadata.Record.catalogSourceDetailFields} {
		var warranty string
		var structuredWarranty struct {
			Period string          `json:"period"`
			Terms  string          `json:"terms"`
			Months json.RawMessage `json:"months"`
		}
		_ = json.Unmarshal(source.Warranty, &warranty)
		_ = json.Unmarshal(source.Warranty, &structuredWarranty)
		fields = append(fields,
			catalogSpec{Name: "Hãng sản xuất", Value: source.Manufacturer},
			catalogSpec{Name: "Thương hiệu", Value: source.Brand},
			catalogSpec{Name: "Model", Value: source.Model},
			catalogSpec{Name: "Mã model", Value: source.ModelCode},
			catalogSpec{Name: "Xuất xứ", Value: source.Origin},
			catalogSpec{Name: "Nước sản xuất", Value: source.Country},
			catalogSpec{Name: "Nước sản xuất", Value: source.CountrySnake},
			catalogSpec{Name: "Bảo hành", Value: warranty},
			catalogSpec{Name: "Thời gian bảo hành", Value: source.WarrantyPeriod},
			catalogSpec{Name: "Thời gian bảo hành", Value: source.WarrantyPeriodSnake},
			catalogSpec{Name: "Thời gian bảo hành", Value: structuredWarranty.Period},
			catalogSpec{Name: "Điều kiện bảo hành", Value: source.WarrantyTerms},
			catalogSpec{Name: "Điều kiện bảo hành", Value: source.WarrantyTermsSnake},
			catalogSpec{Name: "Điều kiện bảo hành", Value: structuredWarranty.Terms},
		)
		for _, raw := range []json.RawMessage{source.WarrantyMonths, source.WarrantyMonthsSnake, structuredWarranty.Months} {
			var months json.Number
			if json.Unmarshal(raw, &months) == nil && months != "" {
				fields = append(fields, catalogSpec{Name: "Thời gian bảo hành", Value: months.String() + " tháng"})
			}
		}
	}
	return sourceProductDetails(specs, append(fields, catalogSpec{Name: "Thương hiệu", Value: brand})...)
}

func sourceSpecsFromClean(raw json.RawMessage) []catalogSpec {
	var clean catalogCleanSource
	if json.Unmarshal(raw, &clean) != nil {
		return nil
	}
	return clean.specifications()
}

func backfillProductDetails(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,brand,COALESCE(specifications_json,''),COALESCE(source_payload_json,'')
		FROM products WHERE (product_details_json IS NULL OR product_details_json='[]')
		AND (COALESCE(specifications_json,'')<>'' OR COALESCE(source_payload_json,'')<>'')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type update struct {
		id   int64
		json string
	}
	var updates []update
	for rows.Next() {
		var item update
		var brand, specsJSON, archiveJSON string
		if err := rows.Scan(&item.id, &brand, &specsJSON, &archiveJSON); err != nil {
			return err
		}
		var specs []catalogSpec
		_ = json.Unmarshal([]byte(specsJSON), &specs)
		var archive struct {
			Clean json.RawMessage   `json:"clean"`
			Data  catalogSourceBody `json:"data"`
		}
		if archiveJSON != "" && json.Unmarshal([]byte(archiveJSON), &archive) == nil {
			if original := sourceSpecsFromClean(archive.Clean); len(specs) == 0 && len(original) != 0 {
				specs = original
			}
		}
		item.json = sourceProductDetailsJSON(archive.Data.productDetails(specs, brand))
		updates = append(updates, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range updates {
		if _, err := tx.ExecContext(ctx, "UPDATE products SET product_details_json=$1 WHERE id=$2 AND COALESCE(product_details_json,'[]')='[]'",
			item.json, item.id); err != nil {
			return err
		}
	}
	return nil
}
