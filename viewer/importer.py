#!/usr/bin/env python3
"""Nạp các file dump MIP (DUM_MIP/<site>/<site>.dump.sql.gz) thành SQLite, mỗi site một file.

    python3 viewer/importer.py              # nạp các dump mới / đã thay đổi
    python3 viewer/importer.py --force      # nạp lại tất cả
    python3 viewer/importer.py --only emin.vn,lidinco.com

Kết quả: viewer/data/sites/<site>.db. Dump được đọc dạng stream (không giải nén ra đĩa).
Nội dung chi tiết (body, metadata, imageUrls) được nén zlib trong bảng `body` (cột `blob`, `clean`).
"""
import argparse
import fcntl
import gzip
import json
import os
import re
import sqlite3
import sys
import time
import zlib
from concurrent.futures import ProcessPoolExecutor, as_completed
from contextlib import closing
from pathlib import Path
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parent
DEFAULT_DUMPS = ROOT.parent / 'DUM_MIP'
OUT = ROOT / 'data' / 'sites'
SCHEMA_VERSION = 5
PROCESSED_IMAGE_COLUMNS = ('processed_image_url', 'processed_image_key', 'processed_image_source')
sys.path.insert(0, str(ROOT))
import normalize as N  # noqa: E402
import quality as Q  # noqa: E402

COPY_RE = re.compile(r'COPY public\."(\w+)" \((.*)\) FROM stdin;')
ESC_RE = re.compile(r'\\(?:([0-7]{1,3})|x([0-9a-fA-F]{1,2})|(.))')
ESC_MAP = {'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v'}


def unesc(s):
    """Giải mã một trường của COPY text format của PostgreSQL."""
    if s == '\\N':
        return None
    if '\\' not in s:
        return s

    def rep(m):
        if m.group(1):
            return chr(int(m.group(1), 8))
        if m.group(2):
            return chr(int(m.group(2), 16))
        c = m.group(3)
        return ESC_MAP.get(c, c)

    return ESC_RE.sub(rep, s)


def pg_array(s):
    """Parse mảng text của Postgres: {a,b,"c,d"} -> list."""
    if not s or s == '{}':
        return []
    s = s[1:-1]
    out, buf, q, i = [], [], False, 0
    while i < len(s):
        ch = s[i]
        if q:
            if ch == '\\' and i + 1 < len(s):
                buf.append(s[i + 1]); i += 2; continue
            if ch == '"':
                q = False
            else:
                buf.append(ch)
        elif ch == '"':
            q = True
        elif ch == ',':
            out.append(''.join(buf)); buf = []
        else:
            buf.append(ch)
        i += 1
    out.append(''.join(buf))
    return [x for x in out if x and x != 'NULL']


PRICE_RE = re.compile(r'^\s*([0-9][0-9.,]*)\s*([A-Za-z]{3})?')


def parse_price(raw, product):
    """Trả về (giá trị số hoặc None, đơn vị tiền, chuỗi gốc). Giá 0 = 'Liên hệ'."""
    text = raw or (str(product.get('price')) if product.get('price') not in (None, '') else None)
    if not text:
        return None, None, None
    m = PRICE_RE.match(text)
    cur = product.get('currency')
    if not m:
        return None, cur, text
    num = m.group(1)
    cur = m.group(2) or cur or ('VND' if 'đ' in text or '₫' in text else None)
    # "1.250.000" (VN) hoặc "1,250,000.00"
    if num.count('.') > 1 or (num.count('.') == 1 and len(num.split('.')[1]) == 3 and ',' not in num):
        num = num.replace('.', '').replace(',', '.')
    else:
        num = num.replace(',', '')
    try:
        val = float(num)
    except ValueError:
        return None, cur, text
    return (val if val > 0 else None), cur, text


BLOB_I, CLEAN_I = 20, 24   # vị trí blob/clean trong bộ 30 giá trị của một dòng


def insert_rows(con, batch):
    con.executemany('INSERT INTO content VALUES (' + ','.join('?' * 28) + ')',
                    [r[:BLOB_I] + r[BLOB_I + 1:CLEAN_I] + r[CLEAN_I + 1:] for r in batch])
    con.executemany('INSERT INTO body VALUES (?,?,?)', [(r[0], r[BLOB_I], r[CLEAN_I]) for r in batch])


def manufacturer_lookup_links(sources):
    """Rank MIP's source pages and document URLs for the catalog lookup."""
    if not isinstance(sources, list):
        return
    for source in sources:
        if not isinstance(source, dict):
            continue
        exact = source.get('match') == 'exact'
        read = source.get('read') is True
        official = source.get('originalPublisher') is True
        priority = 40 * (exact and read and official) + 8 * exact + 4 * (source.get('brandDomain') is True) + 2 * read
        documents = source.get('documents')
        checked = source.get('checkedDocuments')
        links = [(source.get('url'), priority + 1)]
        if isinstance(documents, list):
            checked = checked if isinstance(checked, list) else []
            links.extend((url, priority + (2 if url in checked else 0)) for url in documents)
        for url, score in links:
            if not isinstance(url, str) or len(url) > 2048 or any(ch.isspace() or ch == '\\' for ch in url):
                continue
            try:
                parsed = urlsplit(url)
                if parsed.scheme == 'https' and parsed.hostname and parsed.username is None and parsed.port in (None, 443):
                    yield parsed._replace(fragment='').geturl(), score
            except ValueError:
                continue


SCHEMA = """
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE content (
  id INTEGER PRIMARY KEY,
  cid TEXT, url TEXT, title TEXT, sku TEXT, brand TEXT, category TEXT,
  price REAL, currency TEXT, price_raw TEXT, image TEXT, kind TEXT,
  sku_src TEXT, brand_src TEXT, cat_src TEXT,
  n_images INTEGER, n_tables INTEGER, n_docs INTEGER,
  crawled_at TEXT, removed_at TEXT,
  lang TEXT, chash TEXT, issues TEXT, clean_len INTEGER, n_specs INTEGER,
  dup_of INTEGER, dup_reason TEXT, visible INTEGER DEFAULT 1
);
-- nội dung nén để riêng, giúp bảng content gọn và lọc/đếm nhanh
CREATE TABLE body (id INTEGER PRIMARY KEY, blob BLOB, clean BLOB);
CREATE TABLE failed (kind TEXT, url TEXT, status TEXT, attempts INTEGER, error TEXT, final_url TEXT);
CREATE TABLE manufacturer_lookup_links (
  content_id TEXT NOT NULL, url TEXT NOT NULL, priority INTEGER NOT NULL, updated_at TEXT NOT NULL,
  PRIMARY KEY (content_id, url)
);
"""
POST = """
CREATE INDEX ix_kind ON content(kind);
CREATE INDEX ix_vis ON content(visible, kind);
CREATE INDEX ix_bvk ON content(brand, visible, kind);
CREATE INDEX ix_cvk ON content(category, visible, kind);
CREATE INDEX ix_vkp ON content(visible, kind, price);
CREATE INDEX ix_vki ON content(visible, kind, issues);
CREATE INDEX ix_vkl ON content(visible, kind, lang);
CREATE INDEX ix_dup ON content(dup_of) WHERE dup_of IS NOT NULL;
CREATE VIRTUAL TABLE fts USING fts5(title, sku, brand, category, url,
  content='content', content_rowid='id', tokenize='unicode61 remove_diacritics 2');
INSERT INTO fts(fts) VALUES('rebuild');
INSERT INTO fts(fts) VALUES('optimize');
CREATE TABLE categories AS SELECT category AS name, count(*) AS n, sum(kind='product') AS n_product
  FROM content WHERE visible = 1 AND category IS NOT NULL AND category <> '' GROUP BY category ORDER BY n DESC;
CREATE TABLE brands AS SELECT brand AS name, count(*) AS n, sum(kind='product') AS n_product
  FROM content WHERE visible = 1 AND brand IS NOT NULL AND brand <> '' GROUP BY brand ORDER BY n DESC;
ANALYZE;
"""


def publish_site_db(tmp: Path, final: Path):
    """Carry processed images forward by product identity, since row IDs may change."""
    with open(str(final) + '.lock', 'a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        with closing(sqlite3.connect(tmp.resolve().as_uri(), uri=True)) as con, con:
            for column in PROCESSED_IMAGE_COLUMNS:
                con.execute(f'ALTER TABLE content ADD COLUMN {column} TEXT')
            if final.exists():
                con.execute('ATTACH DATABASE ? AS previous', (final.resolve().as_uri() + '?mode=ro',))
                previous_columns = {c[1] for c in con.execute('PRAGMA previous.table_info(content)')}
                if set(PROCESSED_IMAGE_COLUMNS) <= previous_columns:
                    con.execute("""
                        CREATE TEMP TABLE saved_images (
                            page_url TEXT NOT NULL, cid TEXT NOT NULL, image TEXT NOT NULL,
                            result_url TEXT, object_key TEXT, source_url TEXT,
                            PRIMARY KEY (page_url, cid, image)
                        ) WITHOUT ROWID
                    """)
                    con.execute("""
                        INSERT OR IGNORE INTO saved_images
                        SELECT url, coalesce(cid,''), coalesce(image,''),
                               processed_image_url, processed_image_key, processed_image_source
                        FROM previous.content
                        WHERE kind='product' AND visible=1 AND url<>'' AND processed_image_url<>''
                        ORDER BY id
                    """)
                    con.execute("""
                        UPDATE content SET processed_image_url=s.result_url,
                                           processed_image_key=s.object_key,
                                           processed_image_source=s.source_url
                        FROM saved_images s
                        WHERE content.kind='product' AND content.visible=1
                          AND content.url=s.page_url AND coalesce(content.cid,'')=s.cid
                          AND coalesce(content.image,'')=s.image
                    """)
        os.replace(tmp, final)


def prepass(dump: Path, limit=5000):
    """Đọc nhanh các trang đầu của dump để học đuôi tiêu đề và các dòng lặp (menu/chân trang) của site."""
    titles, learner, cur, cols, n = [], Q.BoilerplateLearner(3000), None, None, 0
    with gzip.open(dump, 'rt', encoding='utf-8', errors='replace') as f:
        for line in f:
            if cur is None:
                m = COPY_RE.match(line)
                if m:
                    cur = m.group(1)
                    cols = [c.strip().strip('"') for c in m.group(2).split(',')]
                continue
            if line.startswith('\\.'):
                if cur == 'Content':
                    break
                cur = None
                continue
            if cur != 'Content':
                continue
            r = dict(zip(cols, line.rstrip('\n').split('\t')))
            titles.append(N.clean(unesc(r.get('title', '\\N'))))
            learner.feed(unesc(r.get('body', '\\N')))
            n += 1
            if n >= limit:
                break
    suffixes, prefix = Q.learn_title_affixes(titles, site_key(dump))
    return frozenset(learner.result()), suffixes, prefix


def site_key(dump: Path):
    return dump.name.replace('.dump.sql.gz', '')


# "MÃ: mô tả" / "MÃ – mô tả" ở đầu tiêu đề (vd bkaii: "NPort S9450I : Bộ chuyển đổi…")
TITLE_SKU = re.compile(r'^\s*([A-Za-z0-9][A-Za-z0-9./+()_\- ]{1,40}?)\s*(?::\s*|\s[–—|-]\s)')


def site_rule(key):
    """Quy tắc riêng theo website trong site_defaults.json (product_url, url_brands, ignore_crawler_category)."""
    try:
        d = json.loads((ROOT / 'site_defaults.json').read_text(encoding='utf-8')).get('sites', {}).get(key, {})
    except Exception:
        return {}
    d = dict(d)
    for k in ('product_url', 'listing_url'):
        if d.get(k):
            d[k] = re.compile(d[k])
    d['url_brands'] = d.get('url_brands') or {}
    return d


def import_dump(dump_path: str, out_dir: str):
    dump = Path(dump_path)
    key = site_key(dump)
    final = Path(out_dir) / f'{key}.db'
    tmp = final.with_suffix('.db.tmp')
    if tmp.exists():
        tmp.unlink()
    t0 = time.time()
    boiler, t_suffixes, t_prefix = prepass(dump)
    rule = site_rule(key)
    con = sqlite3.connect(tmp)
    con.executescript('PRAGMA journal_mode=OFF; PRAGMA synchronous=OFF; PRAGMA page_size=8192;' + SCHEMA)

    counts, url_status, sitemap_status, asset_status = {}, {}, {}, {}
    project, sources, jobs = None, [], []
    batch, fbatch, lookup_batch = [], [], []
    cur_table, cols = None, None
    rid = 0

    def flush():
        if batch:
            insert_rows(con, batch)
            batch.clear()
        if fbatch:
            con.executemany('INSERT INTO failed VALUES (?,?,?,?,?,?)', fbatch)
            fbatch.clear()
        if lookup_batch:
            con.executemany('''
                INSERT INTO manufacturer_lookup_links VALUES (?,?,?,?)
                ON CONFLICT(content_id, url) DO UPDATE SET priority=excluded.priority, updated_at=excluded.updated_at
                WHERE (excluded.priority, excluded.updated_at) >
                      (manufacturer_lookup_links.priority, manufacturer_lookup_links.updated_at)
            ''', lookup_batch)
            lookup_batch.clear()

    with gzip.open(dump, 'rt', encoding='utf-8', errors='replace') as f:
        for line in f:
            if cur_table is None:
                m = COPY_RE.match(line)
                if m:
                    cur_table = m.group(1)
                    cols = [c.strip().strip('"') for c in m.group(2).split(',')]
                    counts.setdefault(cur_table, 0)
                continue
            if line.startswith('\\.'):
                cur_table = None
                continue
            counts[cur_table] += 1
            parts = line.rstrip('\n').split('\t')

            if cur_table == 'Content':
                r = {c: unesc(v) for c, v in zip(cols, parts)}
                meta_raw = r.get('metadata') or '{}'
                try:
                    md = json.loads(meta_raw)
                except ValueError:
                    md = {}
                product = md.get('product') if isinstance(md.get('product'), dict) else {}
                images = pg_array(r.get('imageUrls'))
                inline = [i.get('url') for i in md.get('inlineImages') or [] if isinstance(i, dict) and i.get('url')]
                body = r.get('body') or ''
                title = N.clean(r.get('title'))
                title_missing = not title
                if title_missing:
                    title = Q.fallback_title(md, body)
                title = Q.clean_title(title, t_suffixes, t_prefix)
                sku, sku_src = N.norm_sku(None if rule.get('ignore_crawler_sku') else r.get('catalogSku'), product, body)
                price, currency, price_raw = parse_price(r.get('catalogPrice'), product)
                if price is not None and (currency or 'VND') == 'VND' and price < 1000:
                    price = None  # giá ảo kiểu "9 VND" – vẫn giữ chuỗi gốc ở price_raw
                brand, brand_src = N.norm_brand(product, body, title)
                category, cat_src = N.norm_category(None if rule.get('ignore_crawler_category') else (r.get('catalogCategory') or product.get('category')), md, title)
                url_product = url_listing = False
                if rule.get('product_url'):
                    um = rule['product_url'].search(r.get('sourceUrl') or '')
                    if um:
                        url_product = True
                        seg = um.groupdict().get('brand')
                        if not brand and seg in rule['url_brands']:
                            brand, brand_src = rule['url_brands'][seg], 'đường dẫn'
                        if (sku_src != 'crawler' or rule.get('ignore_crawler_sku')) and title:
                            tm = TITLE_SKU.match(title)
                            cand = tm.group(1).strip() if tm else ''
                            if not cand and not sku:
                                # tên trang chính là mã (advantech "AIMB-522") hoặc bắt đầu bằng mã ("AIM-77S Magnetic…")
                                toks = title.split()
                                first = toks[0]
                                if re.search(r'\d', first) and (len(toks) == 1 or re.fullmatch(r'[A-Za-z0-9]+(?:-[A-Za-z0-9]+)+', first)):
                                    cand = first
                                    for t in toks[1:3]:  # đuôi phiên bản: "AIMB-279 A1", "AMAX-7570 V2"
                                        if not re.fullmatch(r'[A-Z]\d{1,2}|V\d{1,2}', t):
                                            break
                                        cand += ' ' + t
                            if cand and (re.search(r'\d', cand) or re.fullmatch(r'[A-Z]{2,}(?:-[A-Z0-9]+)+', cand)):
                                sku, sku_src = cand, 'suy từ tên'
                        # đường dẫn ngắn, không số, không mã (vd /san-pham/moxa/industrial-switches) là trang nhóm
                        slug = um.groupdict().get('slug') or ''
                        if not sku and not re.search(r'\d', slug) and slug.count('-') < 3:
                            url_product, url_listing = False, True
                pics = [u for u in inline + images if not Q.UI_IMAGE.search(u)]
                image = r.get('catalogImageUrl') or (pics[0] if pics else None)
                url = r.get('sourceUrl')
                clean = Q.extract_main(body, title, boiler, md.get('mainHeading')) or {'text': '', 'specs': []}
                kind = Q.classify(url, title, md, url_product or bool(sku or price or (brand and (category or len(clean['specs']) >= 2))))
                if rule.get('listing_url') and kind != 'junk' and rule['listing_url'].search(url or ''):
                    url_listing = True
                if url_listing and kind != 'junk':
                    kind = 'listing'
                lang = Q.detect_lang(md, url, title, body)
                clean_len = len(clean['text']) + sum(len(k) + len(v) for k, v in clean['specs'])
                issues = Q.issues_for(kind, title_missing, image, sku, brand, category, clean_len)
                tables = md.get('tables') or []
                specs = md.get('specifications') or []
                blob = ('{"body":' + json.dumps(r.get('body')) +
                        ',"description":' + json.dumps(r.get('description')) +
                        ',"imageUrls":' + json.dumps(images) +
                        ',"reviewedAt":' + json.dumps(r.get('reviewedAt')) +
                        ',"workspaceCategory":' + json.dumps(r.get('workspaceCategory')) +
                        ',"crawler":' + json.dumps({k: r.get(k) for k in ('title', 'catalogSku', 'catalogCategory', 'catalogPrice', 'catalogImageUrl')}) +
                        ',"metadata":' + (meta_raw if md else '{}') + '}')
                rid += 1
                batch.append((rid, r.get('id'), r.get('sourceUrl'), title, sku, brand, category,
                              price, currency, price_raw, image, kind, sku_src, brand_src, cat_src,
                              len(set(images) | set(inline)), len(tables) + (1 if specs else 0),
                              len(md.get('documentUrls') or []),
                              r.get('updatedAt') or r.get('createdAt'), r.get('catalogRemovedAt'),
                              zlib.compress(blob.encode('utf-8'), 6),
                              lang, r.get('contentHash'), issues,
                              zlib.compress(json.dumps(clean, ensure_ascii=False).encode('utf-8'), 6),
                              clean_len, len(clean['specs']), None, None, 0 if kind == 'junk' else 1))
                if len(batch) >= 2000:
                    flush()
                if rid % 100000 == 0:
                    print(f'  {key}: {rid:,} trang ({time.time() - t0:.0f}s)', flush=True)

            elif cur_table == 'ManufacturerLookup':
                row = {c: unesc(v) for c, v in zip(cols, parts)}
                if not row.get('contentId'):
                    continue
                try:
                    lookup_sources = json.loads(row.get('sources') or '[]')
                except ValueError:
                    continue
                lookup_batch.extend((row['contentId'], url, score, row.get('updatedAt') or '')
                                    for url, score in manufacturer_lookup_links(lookup_sources))
                if len(lookup_batch) >= 2000:
                    flush()
            elif cur_table == 'CrawlUrl':
                d = dict(zip(cols, parts))
                st = d.get('status')
                url_status[st] = url_status.get(st, 0) + 1
                if st not in ('SUCCEEDED', 'PENDING'):
                    r = {c: unesc(v) for c, v in d.items()}
                    fbatch.append(('url', r.get('url'), st, int(r.get('attempts') or 0), r.get('error'), r.get('finalUrl')))
            elif cur_table == 'CrawlSitemap':
                r = {c: unesc(v) for c, v in zip(cols, parts)}
                st = r.get('status')
                sitemap_status[st] = sitemap_status.get(st, 0) + 1
                fbatch.append(('sitemap', r.get('url'), st, 0, r.get('error'), None))
            elif cur_table == 'CrawlAsset':
                d = dict(zip(cols, parts))
                st = d.get('status')
                asset_status[st] = asset_status.get(st, 0) + 1
                if st not in ('SUCCEEDED',):
                    r = {c: unesc(v) for c, v in d.items()}
                    fbatch.append(('asset', r.get('url'), st, 0, r.get('error'), r.get('contentType')))
            elif cur_table in ('Project', 'Source', 'CrawlJob'):
                r = {c: unesc(v) for c, v in zip(cols, parts)}
                if cur_table == 'Project':
                    project = r
                elif cur_table == 'Source':
                    sources.append(r)
                else:
                    r.pop('discoveredUrls', None)  # có thể rất lớn
                    jobs.append(r)
            if len(fbatch) >= 2000:
                flush()
    flush()
    con.commit()
    print(f'  {key}: đọc xong {rid:,} trang, đang tìm trang trùng…', flush=True)
    dups = Q.find_duplicates(con.execute('SELECT id, url, sku, lang, chash, kind, brand FROM content'))
    con.executemany('UPDATE content SET dup_of = ?, dup_reason = ?, visible = 0 WHERE id = ?',
                    [(c, why, i) for i, (c, why) in dups.items()])
    con.commit()
    merged = merge_jsonl(con, dump.parent / 'products.jsonl') if rule.get('merge_jsonl') else None
    if merged:
        rid = con.execute('SELECT count(*) FROM content').fetchone()[0]
    quality = {
        'kinds': dict(con.execute('SELECT kind, count(*) FROM content WHERE visible = 1 GROUP BY kind').fetchall()),
        'kinds_all': dict(con.execute('SELECT kind, count(*) FROM content GROUP BY kind').fetchall()),
        'langs': dict(con.execute("SELECT coalesce(lang, '?'), count(*) FROM content GROUP BY 1").fetchall()),
        'dups': dict(con.execute('SELECT dup_reason, count(*) FROM content WHERE dup_of IS NOT NULL GROUP BY 1').fetchall()),
        'issues': {k: con.execute("SELECT count(*) FROM content WHERE visible = 1 AND kind = 'product' AND issues LIKE ?",
                                  (f'%{k}%',)).fetchone()[0] for k in Q.ISSUES},
        'issues_page': con.execute("SELECT count(*) FROM content WHERE visible = 1 AND kind = 'page' AND issues LIKE '%thin%'").fetchone()[0],
        'boilerplate_lines': len(boiler), 'title_suffixes': sorted(t_suffixes)[:10], 'title_prefix': t_prefix,
    }
    print(f'  {key}: trùng {sum(quality["dups"].values()):,}, đang tạo chỉ mục tìm kiếm…', flush=True)
    con.executescript(POST)
    st = dump.stat()
    meta = {
        'schema': SCHEMA_VERSION, 'site': key, 'dump': str(dump), 'dump_size': st.st_size,
        'dump_mtime': st.st_mtime, 'imported_at': time.strftime('%Y-%m-%d %H:%M:%S'),
        'project': project, 'sources': sources, 'jobs': jobs, 'table_counts': counts,
        'url_status': url_status, 'sitemap_status': sitemap_status, 'asset_status': asset_status,
        'n_content': rid, 'n_visible': sum(quality['kinds'].values()),
        'n_product': quality['kinds'].get('product', 0), 'n_listing': quality['kinds'].get('listing', 0),
        'n_page': quality['kinds'].get('page', 0), 'quality': quality,
    }
    if merged:
        meta['merged_jsonl'] = merged
    con.executemany('INSERT INTO meta VALUES (?,?)', [(k, json.dumps(v, ensure_ascii=False)) for k, v in meta.items()])
    con.commit()
    con.execute('VACUUM') if rid < 200000 else None
    con.close()
    publish_site_db(tmp, final)
    if merged:
        # bản "<site>-products" riêng lúc trước giờ đã nằm trong db này -> xoá để không hiện 2 mục
        (Path(out_dir) / f'{key}-products.db').unlink(missing_ok=True)
    return key, rid, time.time() - t0


def url_key(u):
    u = (u or '').strip().lower().split('#')[0].split('?')[0]
    return re.sub(r'^https?://(www\.)?', '', u).rstrip('/')


def merge_jsonl(con, src: Path):
    """site_defaults "merge_jsonl": gộp products.jsonl (bản sản phẩm đã làm sạch) vào db của dump cùng thư mục.
    Trang dump cùng đường dẫn được thay bằng bản đã làm sạch (dữ liệu gốc của dump giữ trong blob, khoá 'dump');
    sản phẩm không có trong dump được thêm mới. Các trang khác của dump giữ nguyên."""
    if not src.exists():
        return None
    rows, batch = jsonl_rows(src)
    # trang dump theo đường dẫn: ưu tiên trang đang hiện, rồi trang sản phẩm
    by_url = {}
    for i, u, kind, vis in con.execute('SELECT id, url, kind, visible FROM content ORDER BY visible DESC, kind = \'product\' DESC, id'):
        by_url.setdefault(url_key(u), i)
    next_id = (con.execute('SELECT max(id) FROM content').fetchone()[0] or 0) + 1
    replaced, added, cols = 0, 0, None
    for r in batch:
        target = by_url.get(url_key(r[2]))
        blob = json.loads(zlib.decompress(r[BLOB_I]))
        if target is None:
            r = (next_id,) + r[1:]
            next_id += 1
            added += 1
            insert_rows(con, [r])
            continue
        old = con.execute('SELECT blob FROM body WHERE id = ?', (target,)).fetchone()
        if old and old[0]:
            blob['dump'] = json.loads(zlib.decompress(old[0]))
        r = (target,) + r[1:]
        r = r[:BLOB_I] + (zlib.compress(json.dumps(blob, ensure_ascii=False).encode('utf-8'), 6),) + r[BLOB_I + 1:]
        if cols is None:
            cols = [c[1] for c in con.execute('PRAGMA table_info(content)')]
        vals = r[:BLOB_I] + r[BLOB_I + 1:CLEAN_I] + r[CLEAN_I + 1:]
        con.execute(f'UPDATE content SET {", ".join(c + " = ?" for c in cols[1:])} WHERE id = ?', vals[1:] + (target,))
        con.execute('UPDATE body SET blob = ?, clean = ? WHERE id = ?', (r[BLOB_I], r[CLEAN_I], target))
        # trang dump khác trỏ "trùng" về trang này vẫn ẩn; trang này luôn hiện
        replaced += 1
    con.commit()
    st = src.stat()
    return {'file': str(src), 'size': st.st_size, 'mtime': st.st_mtime, 'n': len(rows), 'replaced': replaced, 'added': added}


REBUILD = """
INSERT INTO fts(fts) VALUES('rebuild');
DROP TABLE IF EXISTS brands;
CREATE TABLE brands AS SELECT brand AS name, count(*) AS n, sum(kind='product') AS n_product
  FROM content WHERE visible = 1 AND brand IS NOT NULL AND brand <> '' GROUP BY brand ORDER BY n DESC;
ANALYZE;
"""


def harmonize(paths):
    """Lượt 2: đồng bộ tên hãng giữa mọi site và suy hãng còn thiếu từ tiêu đề/danh mục."""
    from collections import Counter, defaultdict
    t0 = time.time()
    spell = defaultdict(Counter)
    for p in paths:
        con = sqlite3.connect(f'file:{p}?mode=ro', uri=True)
        for b, n in con.execute("SELECT brand, count(*) FROM content WHERE brand IS NOT NULL "
                                "AND brand_src IN ('crawler', 'nội dung') GROUP BY brand"):
            k = N.brand_key(b)
            if k:
                spell[k][b] += n
        con.close()
    canon, infer, max_n = N.build_brand_dict(spell)
    try:
        defaults = json.loads((ROOT / 'site_defaults.json').read_text(encoding='utf-8')).get('sites', {})
    except (OSError, ValueError):
        defaults = {}
    print(f'Đồng bộ hãng: {len(canon):,} tên hãng, {len(infer):,} dùng để suy luận', flush=True)
    for p in paths:
        con = sqlite3.connect(p)
        con.execute('PRAGMA synchronous=OFF')
        ren = []
        for (b,) in con.execute('SELECT DISTINCT brand FROM content WHERE brand IS NOT NULL'):
            c = canon.get(N.brand_key(b))
            if c and c != b:
                ren.append((c, b))
        con.executemany('UPDATE content SET brand = ? WHERE brand = ?', ren)
        site_brand = defaults.get(Path(p).stem, {}).get('brand')
        n_site = 0
        if site_brand:
            n_site = con.execute(
                "UPDATE content SET brand = ?, brand_src = 'hãng của website', "
                "issues = nullif(trim(replace(replace(coalesce(issues, ''), 'no_brand', ''), ',,', ','), ','), '') "
                "WHERE brand IS NULL", (site_brand,)).rowcount
        upd = []
        for rid, title, cat in con.execute('SELECT id, title, category FROM content WHERE brand IS NULL'):
            b = N.find_brand(infer, max_n, title, cat)
            if b:
                upd.append((b, rid))
        con.executemany("UPDATE content SET brand = ?, brand_src = 'suy từ tên', "
                        "issues = nullif(trim(replace(replace(coalesce(issues, ''), 'no_brand', ''), ',,', ','), ','), '') "
                        "WHERE id = ?", upd)
        if ren or upd or n_site:
            con.executescript(REBUILD)
            row = con.execute("SELECT value FROM meta WHERE key = 'quality'").fetchone()
            if row:
                qd = json.loads(row[0])
                qd.setdefault('issues', {})['no_brand'] = con.execute(
                    "SELECT count(*) FROM content WHERE visible = 1 AND kind = 'product' AND issues LIKE '%no_brand%'").fetchone()[0]
                con.execute("UPDATE meta SET value = ? WHERE key = 'quality'", (json.dumps(qd, ensure_ascii=False),))
        con.execute("INSERT OR REPLACE INTO meta VALUES ('harmonized', ?)", (json.dumps({
            'at': time.strftime('%Y-%m-%d %H:%M:%S'), 'renamed_brands': len(ren), 'inferred_brand': len(upd)}),))
        con.commit()
        con.close()
        print(f'  {Path(p).stem}: gộp {len(ren):,} cách viết hãng, suy thêm hãng cho {len(upd):,} trang', flush=True)
    print(f'Đồng bộ xong trong {time.time() - t0:.0f}s', flush=True)


# ---------------- Định dạng mới: <site>/products.jsonl (+ images/) ----------------
SPEC_JUNK_VAL = {'tải xuống', 'download', 'xem thêm', 'đang cập nhật', ''}
CAT_SKIP = {'sản phẩm', 'products', 'product', 'all products', 'bạn đang ở:', 'bạn đang ở', 'trang chủ', 'home', 'meters'}


def jsonl_key(d: Path):
    # nếu cùng thư mục đã có dump thì đặt tên riêng để không đè lên nhau
    return d.name + ('-products' if list(d.glob('*.dump.sql.gz')) else '')


def jsonl_rows(src: Path):
    """Đọc products.jsonl -> (các bản ghi gốc, các dòng content/body theo đúng thứ tự cột của insert_rows)."""
    folder = src.parent
    rows = [json.loads(l) for l in open(src, encoding='utf-8') if l.strip()]
    batch = []
    for rid, r in enumerate(rows, 1):
        name = N.clean(r.get('name')) or N.clean(r.get('slug'))
        specs, features, pairs = [], [], list((r.get('specs') or {}).items())
        for x in r.get('specs_extra') or []:
            if isinstance(x, (list, tuple)) and len(x) == 2:
                pairs.append(tuple(x))
            elif isinstance(x, dict):
                pairs.append((x.get('name') or x.get('key') or '', x.get('value') or ''))
            elif isinstance(x, str) and len(x.strip()) > 25 and 'without notice' not in x:
                features.append('• ' + x.strip())
        for k, v in pairs:
            k, v = N.clean(str(k)), N.clean(str(v))
            if not k or (v or '').lower() in SPEC_JUNK_VAL or re.search(r'\.(pdf|docx?|xlsx?|zip)$', k, re.I):
                continue
            specs.append([k, v])
        desc = r.get('description_md') or ''
        desc = '\n'.join(l for l in desc.split('\n') if 'Đang tải thông số' not in l)
        text = '\n'.join(x for x in [r.get('short_desc') or '', desc, '\n'.join(features)] if x.strip())
        path = [N.clean(c) for c in (r.get('category_path') or []) if N.clean(c)]
        path = [c for c in path if c.lower() not in CAT_SKIP]
        if path and name and path[-1].lower() == name.lower():
            path = path[:-1]
        # phần tử cuối là tên một sản phẩm (có mã model, dài) chứ không phải danh mục -> bỏ
        if path and len(path[-1]) > 25 and re.search(r'[A-Z]{2,}\d|\d[A-Z]{2,}|:\s', path[-1]):
            path = path[:-1]
        category = ' › '.join(path[-3:]) or None
        brand = N.clean_brand(r.get('brand'))
        sku = N.clean_sku(r.get('model_code'))
        product = {'price': r.get('price'), 'brand': brand, 'sku': sku}
        price, currency, price_raw = parse_price(r.get('price'), product) if r.get('price') else (None, None, None)
        local = [f'/media/{folder.name}/images/{x}' for x in (r.get('images_local') or [])]
        remote = list(r.get('images') or [])
        image = (local or [None])[0] or (remote or [None])[0]
        docs = [x.get('url') if isinstance(x, dict) else x for x in (r.get('documents') or [])]
        docs = [x for x in docs if x]
        md = {'product': product, 'markdown': desc, 'documentUrls': docs, 'specifications': {k: v for k, v in specs},
              'inlineImages': [{'url': u} for u in local + remote], 'mainHeading': name, 'source_format': 'products.jsonl',
              'record': {k: v for k, v in r.items() if k not in ('description_md',)}}
        lang = Q.detect_lang({}, r.get('source_url'), name, text)
        clean = {'text': text, 'specs': specs, 'start': 'dữ liệu có cấu trúc', 'cut': None,
                 'kept_lines': len(text.split('\n')) + len(specs), 'total_lines': len(text.split('\n')) + len(specs)}
        clean_len = len(text) + sum(len(k) + len(v or '') for k, v in specs)
        issues = Q.issues_for('product', not r.get('name'), image, sku, brand, category, clean_len)
        blob = json.dumps({'body': desc, 'description': r.get('short_desc'), 'imageUrls': local + remote,
                           'crawler': {'title': r.get('name'), 'catalogSku': r.get('model_code'), 'catalogCategory': r.get('category_path'),
                                       'catalogPrice': r.get('price')}, 'metadata': md}, ensure_ascii=False)
        batch.append((rid, str(r.get('id')), r.get('source_url'), name, sku, brand, category, price, currency, price_raw, image,
                      'product', 'crawler' if sku else None, 'crawler' if brand else None, 'crawler' if category else None,
                      len(local) + len(remote), 1 if specs else 0, len(docs), r.get('last_crawled_at'), None,
                      zlib.compress(blob.encode('utf-8'), 6), lang, None, issues,
                      zlib.compress(json.dumps(clean, ensure_ascii=False).encode('utf-8'), 6), clean_len, len(specs),
                      None, None, 1))
    return rows, batch


def import_jsonl(src_path: str, out_dir: str):
    src = Path(src_path)
    folder = src.parent
    key = jsonl_key(folder)
    final = Path(out_dir) / f'{key}.db'
    tmp = final.with_suffix('.db.tmp')
    if tmp.exists():
        tmp.unlink()
    t0 = time.time()
    rows, batch = jsonl_rows(src)
    con = sqlite3.connect(tmp)
    con.executescript('PRAGMA journal_mode=OFF; PRAGMA synchronous=OFF; PRAGMA page_size=8192;' + SCHEMA)
    insert_rows(con, batch)
    con.commit()
    dups = Q.find_duplicates(con.execute('SELECT id, url, sku, lang, chash, kind, brand FROM content'))
    con.executemany('UPDATE content SET dup_of = ?, dup_reason = ?, visible = 0 WHERE id = ?',
                    [(c, why, i) for i, (c, why) in dups.items()])
    con.commit()
    con.executescript(POST)
    n_vis = con.execute('SELECT count(*) FROM content WHERE visible = 1').fetchone()[0]
    quality = {
        'kinds': {'product': n_vis}, 'kinds_all': {'product': len(rows)},
        'langs': dict(con.execute("SELECT coalesce(lang, '?'), count(*) FROM content GROUP BY 1").fetchall()),
        'dups': dict(con.execute('SELECT dup_reason, count(*) FROM content WHERE dup_of IS NOT NULL GROUP BY 1').fetchall()),
        'issues': {k: con.execute("SELECT count(*) FROM content WHERE visible = 1 AND issues LIKE ?", (f'%{k}%',)).fetchone()[0]
                   for k in Q.ISSUES},
        'boilerplate_lines': 0, 'title_suffixes': [], 'title_prefix': None, 'source_format': 'products.jsonl',
    }
    st = src.stat()
    domain = (rows[0].get('domain') if rows else None) or folder.name
    meta = {
        'schema': SCHEMA_VERSION, 'site': key, 'dump': str(src), 'dump_size': st.st_size, 'dump_mtime': st.st_mtime,
        'imported_at': time.strftime('%Y-%m-%d %H:%M:%S'), 'project': {'name': domain},
        'sources': [{'url': f'https://{domain}'}], 'jobs': [], 'table_counts': {'products.jsonl': len(rows)},
        'url_status': {}, 'sitemap_status': {}, 'asset_status': {},
        'n_content': len(rows), 'n_visible': n_vis, 'n_product': n_vis, 'n_listing': 0, 'n_page': 0, 'quality': quality,
        'source_format': 'products.jsonl',
    }
    con.executemany('INSERT INTO meta VALUES (?,?)', [(k, json.dumps(v, ensure_ascii=False)) for k, v in meta.items()])
    con.commit()
    con.execute('VACUUM')
    con.close()
    publish_site_db(tmp, final)
    return key, len(rows), time.time() - t0


def is_fresh(dump: Path, db: Path):
    if not db.exists():
        return False
    try:
        con = sqlite3.connect(f'file:{db}?mode=ro', uri=True)
        m = dict(con.execute("SELECT key, value FROM meta WHERE key IN ('schema','dump_size','dump_mtime','merged_jsonl')").fetchall())
        con.close()
        st = dump.stat()
        ok = (json.loads(m.get('schema', '0')) == SCHEMA_VERSION and json.loads(m['dump_size']) == st.st_size
              and abs(json.loads(m['dump_mtime']) - st.st_mtime) < 1)
        # dump gộp kèm products.jsonl: jsonl đổi / mới bật hoặc tắt merge_jsonl thì nạp lại
        j = dump.parent / 'products.jsonl'
        want = dump.name.endswith('.dump.sql.gz') and site_rule(site_key(dump)).get('merge_jsonl') and j.exists()
        had = json.loads(m['merged_jsonl']) if m.get('merged_jsonl') else None
        if want:
            js = j.stat()
            ok = ok and bool(had) and had['size'] == js.st_size and abs(had['mtime'] - js.st_mtime) < 1
        else:
            ok = ok and not had
        return ok
    except Exception:
        return False


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument('--dumps', default=str(DEFAULT_DUMPS), help='thư mục chứa dump (mặc định: DUM_MIP)')
    ap.add_argument('--force', action='store_true', help='nạp lại cả dump chưa thay đổi')
    ap.add_argument('--only', help='danh sách site, phân tách bằng dấu phẩy')
    ap.add_argument('--jobs', type=int, default=min(6, os.cpu_count() or 2))
    ap.add_argument('--no-harmonize', action='store_true', help='bỏ qua bước đồng bộ hãng giữa các site')
    ap.add_argument('--harmonize-only', action='store_true', help='chỉ chạy bước đồng bộ hãng (không nạp lại)')
    ap.add_argument('--folder', help='chỉ nạp các nguồn trong thư mục DUM_MIP/<folder> (dùng cho mục "Nạp dữ liệu" trên web)')
    ap.add_argument('--status-json', action='store_true', help='in trạng thái các nguồn dạng JSON rồi thoát')
    a = ap.parse_args()

    OUT.mkdir(parents=True, exist_ok=True)
    if a.harmonize_only:
        harmonize(sorted(str(p) for p in OUT.glob('*.db')))
        return
    # Hai định dạng: dump PostgreSQL (*.dump.sql.gz) và products.jsonl; thư mục không có file nào thì bỏ qua
    sources = [(d, site_key(d), import_dump) for d in Path(a.dumps).glob('*/*.dump.sql.gz')]
    # site_defaults.json: "dump_only": true -> bỏ qua products.jsonl khi thư mục đã có dump mới hơn
    try:
        sdef = json.loads((ROOT / 'site_defaults.json').read_text(encoding='utf-8')).get('sites', {})
    except Exception:
        sdef = {}
    sources += [(j, jsonl_key(j.parent), import_jsonl) for j in Path(a.dumps).glob('*/products.jsonl')
                if not (sdef.get(j.parent.name, {}).get('dump_only') or sdef.get(j.parent.name, {}).get('merge_jsonl'))]
    sources.sort(key=lambda t: -t[0].stat().st_size)
    # site gộp jsonl vào dump: xoá db "<site>-products" riêng còn sót từ trước (kể cả khi lần này không cần nạp lại)
    for d in Path(a.dumps).glob('*/*.dump.sql.gz'):
        if sdef.get(site_key(d), {}).get('merge_jsonl') and not a.status_json:
            old = OUT / f'{site_key(d)}-products.db'
            if old.exists():
                old.unlink()
                print(f'đã xoá {old.name} (đã gộp vào {site_key(d)})', flush=True)
    if a.status_json:
        out = []
        for path, key, _ in sources:
            st = path.stat()
            db = OUT / f'{key}.db'
            out.append({'folder': path.parent.name, 'file': path.name, 'key': key, 'size': st.st_size,
                        'mtime': st.st_mtime, 'imported': db.exists(), 'fresh': is_fresh(path, db),
                        'db_size': db.stat().st_size if db.exists() else 0})
        print(json.dumps(out, ensure_ascii=False))
        return
    if a.only:
        want = {s.strip() for s in a.only.split(',')}
        sources = [t for t in sources if t[1] in want]
    if a.folder:
        sources = [t for t in sources if t[0].parent.name == a.folder]
    todo = [t for t in sources if a.force or not is_fresh(t[0], OUT / f'{t[1]}.db')]
    print(f'{len(sources)} nguồn dữ liệu, cần nạp {len(todo)}: {", ".join(t[1] for t in todo) or "(không có)"}', flush=True)
    errors = 0
    with ProcessPoolExecutor(max_workers=max(1, a.jobs)) as ex:
        futs = {ex.submit(fn, str(path), str(OUT)): key for path, key, fn in todo}
        for fu in as_completed(futs):
            try:
                key, n, sec = fu.result()
                print(f'✔ {key}: {n:,} trang trong {sec / 60:.1f} phút', flush=True)
            except Exception as e:
                errors += 1
                print(f'✘ {futs[fu]}: {e!r}', flush=True)
    if not a.no_harmonize and (todo or not a.only):
        harmonize(sorted(str(p) for p in OUT.glob('*.db')))
    sys.exit(1 if errors else 0)


if __name__ == '__main__':
    main()
