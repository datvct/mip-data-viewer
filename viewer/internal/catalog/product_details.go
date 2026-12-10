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

func sourceProductDetails(specs []catalogSpec) []catalogProductDetail {
	details := make([]catalogProductDetail, 0)
	seen := make(map[catalogProductDetail]bool)
	for _, spec := range specs {
		label := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(spec.Name), ":："))
		var key string
		switch strings.ToLower(label) {
		case "model", "model sản phẩm", "mã model", "model number":
			key = "model"
		case "xuất xứ", "nước sản xuất", "country of origin", "origin":
			key = "origin"
		case "hãng sản xuất", "nhà sản xuất", "manufacturer":
			key = "manufacturer"
		case "bảo hành", "thời gian bảo hành", "warranty":
			key = "warranty"
		}
		if key == "" || strings.TrimSpace(spec.Value) == "" {
			continue
		}
		detail := catalogProductDetail{Key: key, Name: spec.Name, Value: spec.Value}
		if !seen[detail] {
			seen[detail] = true
			details = append(details, detail)
		}
	}
	return details
}

func sourceProductDetailsJSON(specs []catalogSpec) string {
	body, _ := json.Marshal(sourceProductDetails(specs))
	return string(body)
}

func sourceSpecsFromClean(raw json.RawMessage) []catalogSpec {
	var clean catalogCleanSource
	if json.Unmarshal(raw, &clean) != nil {
		return nil
	}
	return clean.specifications()
}

func backfillProductDetails(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,COALESCE(specifications_json,''),
		CASE WHEN COALESCE(specifications_json,'') IN ('','[]','null') THEN COALESCE(source_payload_json,'') ELSE '' END
		FROM products WHERE product_details_json IS NULL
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
		var specsJSON, archiveJSON string
		if err := rows.Scan(&item.id, &specsJSON, &archiveJSON); err != nil {
			return err
		}
		var specs []catalogSpec
		_ = json.Unmarshal([]byte(specsJSON), &specs)
		var archive struct {
			Clean json.RawMessage `json:"clean"`
		}
		if archiveJSON != "" && json.Unmarshal([]byte(archiveJSON), &archive) == nil {
			if original := sourceSpecsFromClean(archive.Clean); len(original) != 0 {
				specs = original
			}
		}
		item.json = sourceProductDetailsJSON(specs)
		updates = append(updates, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range updates {
		if _, err := tx.ExecContext(ctx, "UPDATE products SET product_details_json=$1 WHERE id=$2 AND product_details_json IS NULL",
			item.json, item.id); err != nil {
			return err
		}
	}
	return nil
}
