# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Crawl data viewer (`viewer/`)

`viewer/` contains a preview website for the dumps, aimed at non-technical users who browse by industry group → site → product. It has three parts: a Python importer (`importer.py` + `normalize.py`) that builds one SQLite/FTS5 db per site in `viewer/data/sites/`; a Go server (`main.go`, UI embedded from `static/`); and `groups.json`, which maps the user's industry-group table to dumps. For workflows (re-import, normalization rules, rebuild) use the `crawl-viewer` skill in `.claude/skills/crawl-viewer/`. The user-facing docs, in Vietnamese, are in `viewer/README.md`.

```bash
python3 viewer/importer.py        # import new/changed dumps + harmonize brands across sites
viewer/build.sh                   # rebuild the Go binary after changing main.go or static/
viewer/crawl-viewer               # serve on http://localhost:8765 (-host 0.0.0.0 for LAN)
```

## The dumps

This directory has no tests. Besides `viewer/`, it stores **PostgreSQL data dumps** exported from the MIP crawler application (a Prisma-based app; its `background-worker` service does the crawling). There is one dump per crawled website:

```
DUM_MIP/<domain>/<domain>.dump.sql.gz
```

(Exception: `DUM_MIP/draeger.com/` holds `shop.draeger.com.dump.sql.gz`.)

The dumps are large. `emin.vn` and `parts.ttech.vn` are each about 600 MB gzipped, and `hoplongtech.com` is about 265 MB. Stream them with `gzip -dc … | head`/`grep` instead of decompressing to disk or reading them in full.

## Dump format

- These are plain SQL, **data only**: `BEGIN;` followed by `SET client_encoding TO UTF8`, then `COPY public."<Table>" (...) FROM stdin;` blocks, then `COMMIT;`. There is **no `CREATE TABLE` DDL**, so the target database needs the MIP Prisma schema in place before you load a dump.
- Each dump covers one `Project`. Every table in it belongs to that project:
  - `Project` → `Source` (the site's root URLs; a site can have both apex and `www.` sources) → `Content` (the crawled pages/products: `title`, `body`, `imageUrls`, `metadata`, plus `catalogSku`/`catalogPrice`/`catalogCategory`/`catalogImageUrl`)
  - `Project` → `CrawlJob` (job `status` is `SUCCEEDED`/`FAILED`; `error` holds a Vietnamese summary of warnings and failures) → `CrawlUrl`, `CrawlSitemap`, `CrawlAsset` (status of each URL, sitemap and asset)
  - `Content` → `ManufacturerLookup`, `ManufacturerMedia` (enrichment data; often empty)
- IDs are Prisma cuids. Timestamps have no time zone (`YYYY-MM-DD HH:MM:SS.mmm`).
- A `CrawlJob` with status `FAILED` (for example `emin.vn`) can still contain partial `Content`.

## Common commands

`psql` is installed at `/opt/homebrew/bin/psql`.

```bash
# List the tables in a dump and see where each one starts
gzip -dc DUM_MIP/pntech.vn/pntech.vn.dump.sql.gz | grep -n '^COPY '

# Load one dump into a database that already has the MIP schema
gzip -dc DUM_MIP/<domain>/<domain>.dump.sql.gz | psql "$DATABASE_URL" -v ON_ERROR_STOP=1

# Peek at the job summary for every site
for f in DUM_MIP/*/*.gz; do echo "== $f"; gzip -dc "$f" | grep -A1 '^COPY public."CrawlJob"' | tail -1 | cut -c1-200; done
```

All dumps share the same table set, so several can be loaded into one database. Each site's rows are keyed by their own cuids, but some child tables (`CrawlUrl`, `CrawlAsset` and others) have no `id` column, so check for key conflicts if you load the same site twice. Because each dump is wrapped in `BEGIN`/`COMMIT`, a failed load rolls back the whole site.
