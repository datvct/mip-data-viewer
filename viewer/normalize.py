"""Chuẩn hoá các trường sản phẩm giữa các site có cấu trúc khác nhau.

Dùng chung cho importer.py. Mỗi hàm nhận dữ liệu thô của một trang và trả về giá trị đã chuẩn hoá,
kèm nguồn (để biết giá trị lấy từ đâu: crawler / breadcrumb / nội dung trang).
"""
import re

VN_MARK = re.compile(r'[àáạảãâầấậẩẫăằắặẳẵèéẹẻẽêềếệểễìíịỉĩòóọỏõôồốộổỗơờớợởỡùúụủũưừứựửữỳýỵỷỹđ]')
EMPTY_CATS = {'chưa phân loại', 'uncategorized', 'khác', 'other', 'sản phẩm', 'products', 'product', 'home', 'trang chủ'}
HOME_WORDS = {'trang chủ', 'home', 'trang chu', 'startseite', 'sản phẩm', 'products', 'shop', 'cửa hàng', 'product', 'danh mục sản phẩm', 'danh mục', 'chi tiết sản phẩm'}
# breadcrumb chứa các mục này thực chất là menu điều hướng, không phải danh mục
NAV_WORDS = {'giới thiệu', 'liên hệ', 'tin tức', 'about', 'about us', 'contact', 'contact us', 'tuyển dụng', 'blog'}
COUNTRY_RE = re.compile(r'\s*[-–(,]\s*(germany|india|japan|usa|us|italy|korea|china|taiwan|uk|england|france|switzerland|sweden|denmark|finland|spain|canada|singapore|malaysia|thailand|vietnam|việt nam|turkey|poland|netherlands|holland|austria|belgium|czech|israel|brazil|mexico|hungary|russia|australia|norway|scotland|ireland|europe|eu|nhật( bản)?|đức|mỹ|hàn quốc|trung quốc|đài loan|ý|pháp|anh|thụy sĩ|thổ nhĩ kỳ|ba lan|hà lan|châu âu)\s*\)?\.?$', re.I)

# "Thương hiệu: Hans Schmidt", "Hãng sản xuất:\nTonghui", "Hãng: ABB"
BRAND_RE = re.compile(r'(?:Thương\s*hiệu|Hãng\s*sản\s*xuất|Nhà\s*sản\s*xuất|Hãng|Brand|Manufacturer)\s*[:：]\s*\n?\s*([^\n|:]{2,40}?)\s*(?:\n|\||$)', re.I)
SKU_RE = re.compile(r'(?:Mã\s*sản\s*phẩm|Mã\s*hàng|Mã\s*SP|Model|Part\s*(?:No|Number)|SKU|Mã)\s*[:：]\s*\n?\s*([A-Za-z0-9][A-Za-z0-9\-_./+# ]{0,40}?)\s*(?:\n|\||$)', re.I)
BAD_BRAND = re.compile(r'(liên hệ|đang cập nhật|updating|n/a|^-+$|chính hãng|xem thêm|^\d+$|^other$|^others$|^khác$|^no ?brand$|^eo ?brand$|^oem$|^none$|^unbranded$)', re.I)


def clean(s):
    if s is None:
        return None
    s = re.sub(r'\s+', ' ', str(s)).strip(' -–|,;:')
    return s or None


def clean_sku(s):
    s = clean(s)
    if not s or s.startswith('|') or 'thương hiệu' in s.lower() or len(s) > 60 or len(s) < 2:
        return None
    if s.lower() in ('liên hệ', 'đang cập nhật', 'n/a', 'none', 'available', 'model', 'models', 'series', 'sku'):
        return None
    return s


def clean_brand(s):
    s = clean(s)
    if not s:
        return None
    s = PAREN_RE.sub('', s).strip() or s
    s = COUNTRY_RE.sub('', s).strip(' .-–') or s
    if (len(s) > 40 or len(s) < 2 or BAD_BRAND.search(s) or not re.search(r'\w', s) or ',' in s
            or '...' in s or len(s.split()) > 4 or (VN_MARK.search(s.lower()) and len(s.split()) > 2)):
        return None
    return s


def breadcrumb(md):
    """Lấy breadcrumb từ readerBlocks (danh sách đầu tiên bắt đầu bằng 'Trang chủ'/'Home')."""
    for b in (md.get('readerBlocks') or [])[:6]:
        if b.get('kind') != 'list':
            continue
        items = [clean(i.get('text')) for i in b.get('items') or [] if isinstance(i, dict)]
        items = [i for i in items if i]
        if len(items) >= 2 and items[0].lower() in HOME_WORDS:
            if any(i.lower() in NAV_WORDS for i in items):
                continue
            path = [i for i in items[1:] if i.lower() not in HOME_WORDS]
            return path
    return None


def norm_category(raw, md, title):
    """-> (category ' › ' path or None, source)"""
    c = clean(raw)
    if c and re.match(r'https?://', c):
        c = None
    if c and c.lower() not in EMPTY_CATS:
        return c, 'crawler'
    path = breadcrumb(md)
    if path:
        # bỏ phần tử cuối nếu chính là tên trang
        if title and path and clean(path[-1]).lower() == clean(title).lower():
            path = path[:-1]
        path = [p for p in path if p.lower() not in EMPTY_CATS]
        if path:
            return ' › '.join(path[:4]), 'breadcrumb'
    return None, None


PAREN_RE = re.compile(r'\s*\((?:[^)]*(?:sx|sản xuất|xuất xứ|made|chính hãng)[^)]*)\)\s*$', re.I)
SKU_LINE_RE = re.compile(r'^\s*(Mã sản phẩm|Mã hàng|Model|SKU)\s*[:：]', re.I)


def norm_brand(product, body, title=None):
    b = clean_brand(product.get('brand'))
    if b:
        return b, 'crawler'
    if body and title:
        # Kiểu hoplongtech: dòng ngay trên "Mã sản phẩm:" là tên hãng và tên hãng có trong tiêu đề
        lines = body[:3000].split('\n')
        for i, ln in enumerate(lines[1:40], 1):
            if SKU_LINE_RE.match(ln):
                cand = clean_brand(lines[i - 1])
                if cand and len(cand) <= 30 and cand.lower() in title.lower():
                    return cand, 'nội dung'
                break
    if body:
        m = BRAND_RE.search(body[:4000])
        if m:
            b = clean_brand(m.group(1))
            if b:
                return b, 'nội dung'
    return None, None


def norm_sku(raw, product, body):
    s = clean_sku(raw) or clean_sku(product.get('sku'))
    if s:
        return s, 'crawler'
    if body:
        m = SKU_RE.search(body[:4000])
        if m:
            s = clean_sku(m.group(1))
            if s:
                return s, 'nội dung'
    return None, None


# ---------------- Đồng bộ giữa các site (lượt 2) ----------------
STOP_BRANDS = {
    'series', 'digital', 'sensor', 'sensors', 'pro', 'plus', 'mini', 'max', 'standard', 'industrial', 'electric',
    'electronic', 'electronics', 'power', 'smart', 'auto', 'control', 'system', 'systems', 'tech', 'technology',
    'international', 'group', 'global', 'meter', 'tester', 'gas', 'air', 'water', 'test', 'new', 'china', 'japan',
    'germany', 'usa', 'italy', 'korea', 'taiwan', 'other', 'the', 'and', 'for', 'with', 'kit', 'set', 'type', 'model',
    'cable', 'module', 'switch', 'relay', 'motor', 'valve', 'pump', 'led', 'lcd', 'usb', 'wifi', 'rs485', 'pcs', 'box',
    'vietnam', 'viet nam', 'unknown', 'generic', 'original', 'genuine', 'oem', 'odm', 'eu', 'us', 'uk',
}
SPLIT_RE = re.compile(r'[\s/,;:()\[\]|"“”«»]+')


def words(text):
    return [w.strip(".-'") for w in SPLIT_RE.split((text or '').lower()) if w.strip(".-'")]


def brand_key(b):
    return ' '.join(words(b))


def build_brand_dict(spellings):
    """spellings: {key: Counter(spelling -> n)} chỉ từ nguồn tin cậy. -> (canon, infer_dict, max_words)"""
    canon = {k: c.most_common(1)[0][0] for k, c in spellings.items()}
    infer = {}
    for k, c in spellings.items():
        if (sum(c.values()) >= 5 and len(k) >= 3 and not k.isdigit() and not VN_MARK.search(k)
                and k not in STOP_BRANDS and len(k.split()) <= 4):
            infer[k] = canon[k]
    return canon, infer, max((len(k.split()) for k in infer), default=1)


def find_brand(infer, max_n, *texts):
    for text in texts:
        ws = words(text)
        for n in range(min(max_n, len(ws)), 0, -1):
            for i in range(len(ws) - n + 1):
                b = infer.get(' '.join(ws[i:i + n]))
                if b:
                    return b
    return None
