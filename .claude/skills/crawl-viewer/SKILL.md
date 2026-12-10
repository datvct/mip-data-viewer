---
name: crawl-viewer
description: Use when the user adds or updates MIP crawl dumps in DUM_MIP, wants to (re)import them, change industry groups, fix how product fields (brand, SKU, category, price) are normalized across sites, or run/rebuild/debug the crawl data preview website in viewer/.
---

# Crawl viewer: import dumps, normalize, preview

The pipeline is: `DUM_MIP/<site>/<site>.dump.sql.gz` or `DUM_MIP/<site>/products.jsonl` (+ `images/`) → `viewer/importer.py` (`import_dump` / `import_jsonl`, stream parse + normalize) → `viewer/data/sites/<site>.db` (SQLite + FTS5, one file per site) → `viewer/crawl-viewer` (Go binary with the UI embedded from `viewer/static/`).

Read `viewer/README.md` for the user-facing description. The user writes in Vietnamese, so answer and write UI text in Vietnamese.

## Common tasks

**New or updated dump**
```bash
python3 viewer/importer.py            # imports only new/changed dumps (by size+mtime), then harmonizes brands across ALL sites
python3 viewer/importer.py --only site.vn --no-harmonize   # quick single-site test
python3 viewer/importer.py --force    # full rebuild, ~6 min for ~2.5M pages / 21 GB uncompressed
```
- The server picks up a replaced `.db` automatically (it reopens when the file mtime changes). Never restart it just for new data.
- Import writes `<site>.db.tmp` and then renames it, so a failed import leaves the old db in place.
- Disk: the dbs take roughly 1/3 of the uncompressed dump size. Check `df -h` before a `--force` run; free space has been tight (~18 GB).
- Before calling an import done, check coverage per site:
  `sqlite3 viewer/data/sites/X.db "select count(*), avg(sku is not null), avg(brand is not null), avg(category is not null), avg(kind='product') from content"`

**Login (`viewer/internal/auth/`).** `RequireLogin` wraps the mux and checks browser sessions, including for `/media/`. Catalog job endpoints have a separate service token. Password-only login, two fixed roles stored in `data/users.json` (PBKDF2-SHA256): `admin` (import + password management) and `viewer` (read only). Sessions are HMAC-signed cookies (7 days, key in `data/.session-secret`) that carry the role's `stamp`, so changing a password logs out every session of that role. First admin password: `/api/setup` from loopback only, or `./crawl-viewer password admin`. Non-GET requests with a foreign `Origin` are rejected; 5 wrong passwords lock the IP for a few minutes. When testing with a headless browser, log in first via `/login`.

**Import from the website.** The "Nạp dữ liệu" page (`#/?view=import`, `viewer/internal/ingest/`) uploads a `.dump.sql.gz` with a raw `PUT /api/import/upload?folder&name&group&unit` into `DUM_MIP/<folder>/`, optionally adds the site to `groups.json` (it fills an existing `site: null` member whose URL matches, otherwise appends one), then runs `importer.py --folder <folder>` in the background (one job at a time). The page polls `/api/import/job?id`. `/api/import/status` wraps `importer.py --status-json`, and `POST /api/import/run?folder&force=1` re-imports a folder. These routes require the admin role. Uploads are refused when free disk is below 12× the file size + 2 GB.

**products.jsonl sources** (newer crawler export: `name, model_code, brand, specs{}, specs_extra[], description_md, category_path[], images, images_local, documents, source_url`). `import_jsonl` maps them into the same tables; local images are served by the Go server at `/media/<folder>/images/<path>` (regex-restricted to image extensions inside `DUM_MIP/<folder>/images/`). `baa.vn` specs only contain document download links, so they are dropped. If a folder has both a dump and a jsonl, the jsonl site key is `<folder>-products`. Per-site default brands (manufacturer sites) live in `viewer/site_defaults.json` and are applied in `harmonize()` with `brand_src='hãng của website'`; run `python3 viewer/importer.py --harmonize-only` after editing. `site_defaults.json` also holds per-site import rules for dumps whose crawler fields are empty or wrong (used for bkaii.com.vn): `dump_only` (ignore the folder's `products.jsonl` once a dump exists), `ignore_crawler_sku` / `ignore_crawler_category` (crawler wrote neighbouring products' values), `product_url` (regex with `brand`/`slug` groups marking product pages), and `url_brands` (URL segment → brand, `brand_src='đường dẫn'`). The SKU is then taken from a `MODEL: description` title prefix (`TITLE_SKU`), and short digit-free slugs without a SKU become `listing`. These rules only take effect on re-import: `python3 viewer/importer.py --force --only <site>`.

**Industry groups.** Edit `viewer/groups.json`. `site` is the dump file stem, or `null` when the site was not crawled yet. The optional `filter` is an FTS5 expression over title/sku/brand/category/url (for example `"khi OR gas"`); diacritics are removed at index time, so write it without accents. Sites that are not listed show up automatically under "Chưa xếp nhóm". No rebuild is needed.

**Changing normalization.** All per-field rules live in `viewer/normalize.py`; cross-site brand harmonization lives in `harmonize()` in `importer.py`. Workflow:
1. Prototype the rule on random samples from the existing dbs: decompress `body.blob` with `zlib`, then `json.loads` → `{body, description, imageUrls, metadata, crawler, ...}`. Measure coverage before and after for every site, not just the one you are fixing.
2. Look at the values the rule actually produces. Garbage brands ("...", "CE, RoHS2", Vietnamese phrases) and nav-menu breadcrumbs are the usual failure modes.
3. Bump `SCHEMA_VERSION` in `importer.py` whenever the stored columns or derivation rules change, so `is_fresh()` forces a re-import, then run `--force`.
- Keep the `*_src` provenance columns accurate (`crawler`, `nội dung`, `breadcrumb`, `suy từ tên`). The UI uses them to flag inferred values, and the user relies on that when auditing.
- Never drop raw data: anything you derive must leave the original in `blob`.

**Data quality (`viewer/quality.py`).** This module handles page classification (`kind`: product, listing, page, junk), language detection from the actual text (some sites declare the wrong `lang` in their HTML, e.g. sensors.vn says `en`), duplicate detection (`dup_of` + `dup_reason`: bản dịch, trùng đường dẫn, trùng nội dung), title suffix stripping, main-content extraction into the `clean` column, and `issues` flags. The default view filters on `visible = 1`.
- `extract_main()` starts at the first line matching the product title, cuts at `TAIL_MARKERS` (ignoring any in the first 12 lines, because vinacomm has a "Hỏi đáp" button there), and drops `NOISE_LINE` lines plus site boilerplate learned by `prepass()`. Label/value pairs ("Model:" followed by the value on the next line) are never dropped. When adding a marker for a new site, re-run the per-site check (keep ratio and cut marker) on every site.
- Translation matching (`find_duplicates` step 3) only pairs a non-Vietnamese page with a Vietnamese one when the key is unique on the Vietnamese side, the SKU is specific (≥4 chars with a letter, or ≥6 digits), and the brands' first words match. The brand check is skipped only for site-internal IDs (6+ consecutive digits, e.g. semiki `SMK-0000015841`). Looser rules hid real products: emin "Gastec 77" tubes were paired with an APEM "77" switch, and "225-5M-25" belts are made by several brands. A wrong pair hides a product, which is worse than showing a duplicate.
- Known source-data problems that are not bugs: many cambien.com.vn products only say "Nội dung đang cập nhật"; some hoplongtech pages have a title for one SKU and a body for a neighbouring variant; about 521k of emin's English pages have no Vietnamese twin, so they stay visible.
- Do not batch an LLM over all pages (about 2.5M pages, billions of tokens). Read samples, encode rules, and measure per site.

**Performance rules (2.5M rows; emin alone is 1.4M).** These were all measured regressions, keep them:
- `content` is narrow; compressed `blob`/`clean` live in table `body` (same id). Never add wide columns back to `content`: every count/facet would read GBs.
- FTS joins must be `fts CROSS JOIN content c ON c.id = fts.rowid`. A plain JOIN lets SQLite scan `content` first (40 s vs 15 ms on emin).
- Facet queries group by `+c.category` / `+c.brand` (unary plus) so SQLite doesn't walk `ix_cvk`/`ix_bvk` across the whole table.
- Composite indexes `ix_bvk, ix_cvk, ix_vkp, ix_vki, ix_vkl, ix_dup` + `ANALYZE` are in `POST`. Price sort implies `price IS NOT NULL` so `ix_vkp` serves it.
- Before calling a UI change done, time `/api/items` and `/api/facets` on `scope=site:emin.vn` with `lang`, `issue`, `img`, `price` filters; everything should be well under 3 s.

**Changing the UI or server.** Edit `viewer/static/*` or the backend package under `viewer/internal/`, then run `viewer/build.sh`. Static files are embedded, so the binary must be rebuilt and restarted. API: `/api/overview`, `/api/items?scope=all|group:N|member:G:M|site:X|ungrouped&q&kind&category&brand&img&price&specs&sort&page`, `/api/item?site&id`, `/api/site?site`, `/api/failed?site&kind=url|sitemap|asset`, `/api/facets` (same params as items, plus `catp` = whole category branch `X` and `X › …`; returns category/brand counts excluding the facet's own filter), `/api/frame?site&id` (fetches the stored page URL once per host and reports whether `X-Frame-Options`/CSP `frame-ancestors` allow embedding; used by the "Xem trang gốc" tab, which loads the iframe immediately and swaps in an "open in new tab" button if the site blocks framing; it only checks URLs already in the db, never arbitrary ones), `/media/...`.
- Every crawled string is untrusted HTML. Escape it with `esc()` in `app.js`; markdown goes through `marked` and then `DOMPurify`, both vendored in `static/vendor/`.
- Keep the UI working offline. The only external request allowed is Google Fonts, and the page has a system-font fallback.

## Dump format gotchas
- Dumps are data only: `COPY public."Table" (...) FROM stdin;` blocks with no DDL. Always map columns from the COPY header, because column order can differ between dumps.
- Values use Postgres COPY text escaping (`\N`, `\t`, `\n`, `\\`); see `unesc()`. Arrays such as `imageUrls` use `{a,"b,c"}` syntax; see `pg_array()`.
- `CrawlUrl` can be huge (emin.vn has 7.5M rows, 5.7M of them PENDING). Only status counts and non-success rows are stored.
- Price strings vary: `0.00 VND`, `226.204đ`, `10.29 EUR`, `9 VND` (placeholder). See `parse_price()`.
