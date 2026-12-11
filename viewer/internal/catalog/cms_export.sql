CREATE OR REPLACE VIEW cms_products AS
SELECT product.*, md5(to_jsonb(product)::text) AS sync_fingerprint
FROM (
    SELECT p.product_key, p.site, p.source_id, p.content_id, p.source_url,
           p.sku, p.brand, p.category, p.title, p.description, p.short_description,
           p.seo_title, p.meta_description, p.image_url, p.manufacturer_source_url,
           p.primary_document_url,
           COALESCE(NULLIF(p.website_category_path_json, ''), '[]')::jsonb AS category_path,
           COALESCE(NULLIF(p.specifications_json, ''), '[]')::jsonb AS specifications,
           p.processed_image_urls_json::jsonb AS image_urls,
           p.product_details_json::jsonb AS product_details,
           p.product_parts_json::jsonb AS product_parts,
           p.source_parts_json::jsonb AS source_parts,
           COALESCE(NULLIF(p.source_snapshot_json, ''), '{}')::jsonb AS source_snapshot,
           p.manufacturer_sources_json::jsonb AS manufacturer_sources,
           p.manufacturer_references_json::jsonb AS manufacturer_references,
           docs.documents
    FROM publishable_products p
    CROSS JOIN LATERAL (
        SELECT COALESCE(jsonb_agg(jsonb_strip_nulls(jsonb_build_object(
                   'url', link.url,
                   'title', COALESCE(ref.title, NULLIF(regexp_replace(split_part(split_part(link.url, '?', 1), '#', 1), '^.*/', ''), ''), 'Tài liệu kỹ thuật'),
                   'kind', CASE
                       WHEN label.text ~* 'data[[:space:]_.-]*sheet|specifications' THEN 'DATASHEET'
                       WHEN label.text ~* 'manual|manaul|user[[:space:]_.-]*guide|hướng dẫn' THEN 'MANUAL'
                       WHEN label.text ~* 'catalog' THEN 'CATALOG'
                       ELSE 'OTHER'
                   END,
                   'source', CASE
                       WHEN p.manufacturer_sources_json::jsonb ? link.url THEN 'MANUFACTURER'
                       WHEN regexp_replace(lower(split_part(link.url, '/', 3)), '^www[.]', '') = p.site THEN 'DISTRIBUTOR'
                       ELSE 'EXTERNAL'
                   END,
                   'is_pdf', COALESCE(ref.is_pdf, false) OR link.url ~* '[.]pdf([?#]|$)',
                   'is_primary', link.position = 1,
                   'download_page', ref.download_page
               )) ORDER BY link.position), '[]'::jsonb) AS documents
        FROM jsonb_array_elements_text(p.document_urls_json::jsonb) WITH ORDINALITY AS link(url, position)
        LEFT JOIN LATERAL (
            SELECT max(NULLIF(btrim(entry->>'title'), '')) AS title,
                   max(NULLIF(entry->>'download_page', '')) AS download_page,
                   bool_or(entry->>'is_pdf' = 'true' OR NULLIF(entry->>'download_page', '') IS NOT NULL) AS is_pdf
            FROM jsonb_array_elements(p.manufacturer_references_json::jsonb) AS refs(entry)
            WHERE entry->>'url' = link.url
        ) ref ON true
        CROSS JOIN LATERAL (
            SELECT concat_ws(' ', ref.title, regexp_replace(split_part(split_part(link.url, '?', 1), '#', 1), '^.*/', '')) AS text
        ) label
    ) docs
) product;
