"""Kiểm soát chất lượng dữ liệu crawl: phân loại trang, phát hiện trùng lặp, làm sạch tiêu đề,
học phần nội dung lặp (menu/chân trang) và gắn cờ thông tin còn thiếu.

Không xoá dữ liệu gốc: trang trùng/rác chỉ được đánh dấu (dup_of, kind='junk', visible=0).
"""
import re
import unicodedata
from collections import Counter
from urllib.parse import urlsplit

# ---------------- phân loại trang ----------------
JUNK_URL = re.compile(
    r'(/cart\b|/gio-hang|/checkout|/thanh-toan|/login|/dang-nhap|/register|/dang-ky|/my-account|/account/|'
    r'/wishlist|/compare|[?&](s|q|keyword|search|query)=|/search\b|/tim-kiem|\?add-to-cart|/wp-json|/feed/?$|'
    r'/wp-login|/wp-admin|/xmlrpc)', re.I)
JUNK_TITLE = re.compile(
    r'^\s*(404\b|page not found|not found|không tìm thấy|trang không tồn tại|access denied|forbidden|'
    r'just a moment|attention required|error \d{3})', re.I)
LISTING_URL = re.compile(
    r'([?&](page|paged|p)=\d+|/page/\d+/?$|/tags?/|/ptag/|/product-tag/|/danh-muc|/category/|'
    r'/product-category/|/collections?/|/chuyen-muc/|-cp\d+(?:[/?]|$)|/brand/|/thuong-hieu/|/hang-san-xuat/)', re.I)
LISTING_TITLE = re.compile(r'(\s[-–|]\s*Trang\s+\d+\b|\bPage\s+\d+\s+of\b)', re.I)

# ảnh giao diện (logo, icon, nút…) không dùng làm ảnh đại diện
UI_IMAGE = re.compile(r'(logo|icon|favicon|btn[-_]|button|sprite|banner|avatar|loading|placeholder|/skins?/|facebook|zalo|youtube|messenger|hotline|flag|cart|payment|blank\.gif|pixel|\.svg(\?|$))', re.I)

KIND_LABEL = {'product': 'Sản phẩm', 'listing': 'Trang danh mục', 'page': 'Bài viết & trang khác', 'junk': 'Trang rác'}


def classify(url, title, md, is_product):
    u = url or ''
    if JUNK_URL.search(u) or JUNK_TITLE.search(title or ''):
        return 'junk'
    if LISTING_URL.search(u) or LISTING_TITLE.search(title or '') or md.get('catalogCategoryPage'):
        return 'listing'
    return 'product' if is_product else 'page'


LANG_URL = re.compile(r'(?:/|_|lang=)(en|vi|ko|ja|zh|de|fr|th)(?:/|\.aspx|$|&|-)', re.I)


VI_CHARS = re.compile(r'[ăâđêôơưạảấầẩẫậắằẳẵặẹẻẽếềểễệỉịọỏốồổỗộớờởỡợụủứừửữựỳỵỷỹ]', re.I)
HANGUL = re.compile(r'[\uac00-\ud7a3]')
KANA = re.compile(r'[\u3040-\u30ff]')
CJK = re.compile(r'[\u4e00-\u9fff]')


def detect_lang(md, url, title='', body=''):
    """Ưu tiên chữ thật trong trang (nhiều site khai báo sai thuộc tính lang của HTML)."""
    text = (title or '') + '\n' + (body or '')[:3000]
    if len(HANGUL.findall(text)) >= 10:
        return 'ko'
    if len(KANA.findall(text)) >= 10:
        return 'ja'
    if len(CJK.findall(text)) >= 20:
        return 'zh'
    m = LANG_URL.search(urlsplit(url or '').path + '?' + (urlsplit(url or '').query or ''))
    url_lang = m.group(1).lower() if m else None
    vi = len(VI_CHARS.findall(text))
    if vi >= 15 and url_lang in (None, 'vi'):
        return 'vi'
    if url_lang:
        return url_lang
    if vi >= 15:
        return 'vi'
    lang = (md.get('language') or '').lower()[:2]
    if lang and lang != 'vi':
        return lang
    return 'en' if text.strip() else None


def fallback_title(md, body):
    for t in [md.get('mainHeading')] + list(md.get('headings') or [])[:1]:
        if t and str(t).strip():
            return str(t).strip()[:300]
    for line in (body or '').split('\n'):
        if 5 <= len(line.strip()) <= 200:
            return line.strip()
    return None


# ---------------- tiêu đề: bỏ đuôi/tiền tố tên website ----------------
TITLE_SEP = re.compile(r'\s+[|\-–—»:·]+\s+|\s*\|\s*')
TITLE_PREFIXES = ('sản phẩm ', 'chi tiết sản phẩm ', 'product ')


def ascii_fold(s):
    s = unicodedata.normalize('NFKD', s or '')
    s = ''.join(c for c in s if not unicodedata.combining(c)).replace('đ', 'd').replace('Đ', 'D')
    return re.sub(r'[^a-z0-9]', '', s.lower())


def site_token(site):
    parts = [p for p in site.lower().split('.') if p not in ('www', 'shop', 'store', 'parts', 'com', 'vn', 'net', 'org')]
    return ascii_fold(parts[0] if parts else site)[:5]


def learn_title_affixes(titles, site):
    """titles: list[str]. -> (set of suffixes to strip, prefix or None)"""
    tok = site_token(site)
    n = len(titles)
    cnt = Counter()
    for t in titles:
        if not t:
            continue
        for m in TITLE_SEP.finditer(t):
            suf = t[m.start():]
            if len(suf) <= 120:
                cnt[suf] += 1
    thr = max(5, 0.01 * n)
    def first_seg(suf):
        segs = [x for x in TITLE_SEP.split(suf) if x.strip()]
        return segs[0] if segs else ''
    suffixes = {s for s, c in cnt.items() if c >= thr and tok and tok in ascii_fold(first_seg(s))}
    prefix = None
    for p in TITLE_PREFIXES:
        if sum(1 for t in titles if t and t.lower().startswith(p)) >= 0.3 * n:
            prefix = p
    return suffixes, prefix


def clean_title(t, suffixes, prefix):
    if not t:
        return t
    orig = t
    # bỏ đuôi dài nhất khớp, lặp lại vì có site ghép nhiều đuôi
    for _ in range(3):
        best = None
        for m in TITLE_SEP.finditer(t):
            suf = t[m.start():]
            if suf in suffixes:
                best = m.start()
                break
        if best is None:
            break
        t = t[:best].rstrip()
    if prefix and t.lower().startswith(prefix):
        t = t[len(prefix):]
    t = t.strip(' -–|»:')
    return t or orig


# ---------------- nội dung lặp (menu, chân trang) ----------------
class BoilerplateLearner:
    """Đếm các dòng xuất hiện trên nhiều trang của cùng site (học từ mẫu đầu tiên)."""

    def __init__(self, sample=3000):
        self.sample, self.n, self.cnt = sample, 0, Counter()

    def feed(self, text):
        if self.n >= self.sample or not text:
            return
        self.n += 1
        self.cnt.update({ln.strip() for ln in text.split('\n') if ln.strip()})

    def result(self):
        if self.n < 50:
            return []
        thr = 0.3 * self.n
        out = []
        for ln, c in self.cnt.items():
            if c < thr or ln.startswith('#') or ln.startswith('|'):
                continue  # giữ tiêu đề mục và dòng bảng thông số
            out.append(ln)
        return sorted(out)


# ---------------- trùng lặp ----------------
ID_TAIL = re.compile(r'(\d{4,})(?:/pr\.html|\.aspx|\.html?|/?$)')


def url_key(u):
    s = urlsplit(u or '')
    path = re.sub(r'/+$', '', s.path).lower() or '/'
    return s.netloc.lower().removeprefix('www.') + path


def find_duplicates(rows):
    """rows: iterable of (id, url, sku, lang, chash, kind[, brand]).
    -> dict id -> (canonical_id, reason)"""
    rows = list(rows)
    dup = {}

    def rank(r):
        rid, url, sku, lang, chash, kind = r[:6]
        return ('?' in (url or ''), lang not in (None, 'vi'), kind != 'product', rid)

    # 1) cùng đường dẫn (khác www, dấu / cuối, tham số)
    groups = {}
    for r in rows:
        groups.setdefault(url_key(r[1]), []).append(r)
    for g in groups.values():
        if len(g) > 1:
            g.sort(key=rank)
            for r in g[1:]:
                dup[r[0]] = (g[0][0], 'trùng đường dẫn')
    # 2) nội dung giống hệt (contentHash của crawler)
    groups = {}
    for r in rows:
        if r[0] not in dup and r[4] and r[5] != 'junk':
            groups.setdefault(r[4], []).append(r)
    for g in groups.values():
        if len(g) > 1:
            g.sort(key=rank)
            for r in g[1:]:
                dup[r[0]] = (g[0][0], 'trùng nội dung')
    # 3) bản dịch: trang không phải tiếng Việt có bản tiếng Việt cùng mã số trong URL hoặc cùng mã hàng.
    #    Chỉ ghép khi khoá là duy nhất phía tiếng Việt; mã hàng phải đủ đặc trưng (≥4 ký tự, có cả chữ và số)
    #    và nếu cả hai trang đều có hãng thì hãng phải trùng. (Trước đây mã "77" ghép nhầm ống đo Gastec với công tắc APEM.)
    def brand_of(r):
        # so theo từ đầu của tên hãng: "HANNA" = "HANNA Instruments", "Kett" = "KETT Electric"
        w = re.findall(r'[a-z0-9]+', ascii_fold(r[6] or '').lower()) if len(r) > 6 else []
        return w[0] if w else ''

    def strong_sku(v):
        v = (v or '').strip().lower()
        if re.fullmatch(r'[\d\s.\-]+', v):
            return v if len(re.sub(r'\D', '', v)) >= 6 else None   # "77", "112" quá chung
        return v if len(v) >= 4 and re.search(r'[a-z]', v) else None

    vi_tail, vi_sku = {}, {}
    for r in rows:
        if r[0] in dup or r[3] != 'vi' or r[5] in ('junk',):
            continue
        m = ID_TAIL.search(urlsplit(r[1] or '').path)
        if m:
            vi_tail.setdefault(m.group(1), []).append(r)
        k = strong_sku(r[2]) if r[5] == 'product' else None
        if k:
            vi_sku.setdefault(k, []).append(r)
    if vi_tail or vi_sku:
        for r in rows:
            if r[0] in dup or r[3] in (None, 'vi'):
                continue
            cands = []
            m = ID_TAIL.search(urlsplit(r[1] or '').path)
            if m:
                cands = vi_tail.get(m.group(1), [])
            if len(cands) != 1 and r[5] == 'product' and strong_sku(r[2]):
                cands = vi_sku.get(strong_sku(r[2]), [])
            if len(cands) != 1:
                continue
            t = cands[0]
            # mã nội bộ của website (vd semiki "SMK-0000015841") đủ chắc chắn dù hãng ghi lệch;
            # mã kiểu cỡ/quy cách ("225-5M-25") thì nhiều hãng dùng chung nên vẫn phải so hãng
            long_sku = bool(re.search(r'\d{6,}', r[2] or '')) and strong_sku(r[2]) == strong_sku(t[2])
            if not long_sku and brand_of(r) and brand_of(t) and brand_of(r) != brand_of(t):
                continue
            dup[r[0]] = (t[0], 'bản dịch')
    return dup


# ---------------- cờ thiếu thông tin ----------------
ISSUES = {
    'no_image': 'Thiếu ảnh', 'no_sku': 'Thiếu mã hàng', 'no_brand': 'Thiếu hãng',
    'no_category': 'Thiếu danh mục', 'thin': 'Nội dung quá ngắn', 'no_title': 'Không có tiêu đề gốc',
}


def issues_for(kind, title_missing, image, sku, brand, category, body_len):
    out = []
    if title_missing:
        out.append('no_title')
    if kind == 'product':
        if not image:
            out.append('no_image')
        if not sku:
            out.append('no_sku')
        if not brand:
            out.append('no_brand')
        if not category:
            out.append('no_category')
    if kind in ('product', 'page') and body_len < 200:
        out.append('thin')
    return ','.join(out) or None


# ---------------- lọc nội dung chính (bỏ header, footer, sản phẩm liên quan…) ----------------
def fold(s):
    """chuỗi so khớp: thường, bỏ dấu, chỉ giữ chữ/số và khoảng trắng."""
    s = unicodedata.normalize('NFKD', (s or '').lower())
    s = ''.join(c for c in s if not unicodedata.combining(c)).replace('đ', 'd')
    return re.sub(r'\s+', ' ', re.sub(r'[^a-z0-9]+', ' ', s)).strip()


# Dòng mở đầu khối "phần đuôi" – từ đây trở xuống thường không còn là nội dung của sản phẩm
TAIL_MARKERS = [fold(x) for x in [
    'Sản phẩm mới', 'Sản phẩm xem nhiều', 'Sản phẩm liên quan', 'Sản phẩm tương tự', 'Sản phẩm cùng loại',
    'Sản phẩm cùng danh mục', 'Sản phẩm cùng hãng', 'Sản phẩm khác', 'Sản phẩm đã xem', 'Sản phẩm bán chạy',
    'Sản phẩm nổi bật', 'Sản phẩm vừa xem', 'Cùng danh mục', 'Cùng thương hiệu', 'Có thể bạn quan tâm',
    'Có thể bạn cũng thích', 'Bạn có thể thích', 'Gợi ý cho bạn', 'Đánh giá & nhận xét', 'Đánh giá và nhận xét',
    'Đánh giá & Bình luận', 'Đánh giá sản phẩm', 'Bình luận', 'Viết đánh giá', 'Gửi đánh giá', 'Khách hàng đánh giá',
    'Hỏi đáp', 'Hỏi & Đáp', 'Tin tức liên quan', 'Bài viết liên quan', 'Tin liên quan', 'Tin tức mới nhất',
    'Dịch vụ khách hàng', 'Hỗ trợ khách hàng', 'Hỗ trợ & báo giá', 'Đăng ký nhận tin', 'Đăng ký nhận bản tin',
    'Related products', 'Related Products', 'You may also like', 'Customers also viewed', 'Customers also bought',
    'Recently viewed', 'Reviews', 'Customer reviews', 'Related posts', 'Similar products', 'Stay Updated with Offers',
    'Ähnliche Produkte', 'Bewertungen', 'Zubehör und Ersatzteile', 'Sản phẩm đề xuất', 'Sản phẩm gợi ý',
    'Recommended products', 'Recommended', 'Hỏi và đáp',
]]
# mốc tiếng Hàn / Nhật / Trung (fold() bỏ ký tự không phải la-tinh nên so khớp nguyên văn)
TAIL_RAW = {'추천 상품', '관련 상품', '관련상품', '상품평', 'おすすめ商品', '関連商品', 'レビュー', '相关产品', '推荐产品'}
TAIL_PREFIXES = [fold(x) for x in ['Yêu cầu báo giá mọi thiết bị', 'Sản phẩm cùng', 'Đánh giá & bình luận',
                                   'Đánh giá và bình luận', 'Copyright', 'Bản quyền']]

# Dòng rác ở giữa trang: liên hệ, khuyến mãi, nút bấm…
NOISE_LINE = re.compile(
    r'^\s*(?:[*•·\-_]+\s*)*(hotline|điện thoại|dien thoai|tel|phone|fax|email|e-mail|zalo|skype|địa chỉ|dia chi|'
    r'văn phòng|vp |trụ sở|chi nhánh|mst|mã số thuế|vat code|liên hệ:|liên hệ ngay|gọi ngay|chat với|'
    r'yêu cầu báo giá|yêu cầu giá tốt|báo giá sản phẩm|nhận báo giá|đặt hàng|mua ngay|thêm vào giỏ|giỏ hàng|'
    r'add to cart|buy now|miễn phí vận chuyển|tư vấn kĩ thuật miễn phí|tư vấn kỹ thuật miễn phí|đổi trả|'
    r'tạm thời chưa có khuyến mãi|đang có sẵn|còn hàng|hết hàng|tình trạng:|chia sẻ|share|xem thêm|thu gọn|'
    r'\d+ đánh giá|\(\d+ đánh giá\)|0\.0/5|vui lòng đăng nhập|ưu đãi \d+%|mua càng nhiều|chương trình tích điểm|'
    r'giá chưa bao gồm vat|\(giá chưa bao gồm|copyright|all rights reserved|hit enter to search|contact us|item status|'
    r'request a quote|get a quote|sign in|log in|cart$|wishlist|compare$|northern region|southern region|central region)', re.I)
JUNK_LINE = re.compile(r'^[\s_*#•·|\-–—=~()\[\]]*$|^\d+\s*__\s*\d*$|^__+')
SPEC_KEY_BAD = re.compile(r'^(giá|price|hotline|điện thoại|email|địa chỉ|liên hệ|zalo|tel|fax|website|mã số thuế|'
                          r'tình trạng|đang có sẵn|số lượng|quantity|đánh giá)', re.I)


def _is_label(ln):
    return ln.endswith(':') and 1 < len(ln) <= 60


def extract_main(body, title, boilerplate=frozenset(), md_heading=None):
    """-> dict(text, specs, start, cut) hoặc None nếu không có body."""
    if not body:
        return None
    lines = [re.sub(r'\s+', ' ', l).strip() for l in body.split('\n')]
    lines = [l for l in lines if l]
    if not lines:
        return None
    # 1) điểm bắt đầu: dòng đầu tiên trùng tên sản phẩm / tiêu đề chính
    keys = [fold(x) for x in (title, md_heading) if x]
    keys = [k for k in keys if len(k) >= 6]
    start, how = 0, 'đầu trang'
    def hit(fl, k):
        # dòng trùng tên, hoặc dòng = tên + phần mô tả thêm, hoặc dòng là phần lớn của tên
        return fl == k or fl.startswith(k) or (k.startswith(fl) and len(fl) >= 0.6 * len(k))
    for i, l in enumerate(lines[:1500]):
        fl = fold(l)
        if fl and len(fl) >= 6 and any(hit(fl, k) for k in keys):
            start, how = i, 'tên sản phẩm'
            break
    # 2) điểm kết thúc: mốc phần đuôi đầu tiên sau phần thân (bỏ qua mốc nằm trong 3 dòng đầu)
    end, cut = len(lines), None
    for i in range(start + 12, len(lines)):
        fl = fold(lines[i])
        raw = lines[i].strip(' 💬ⓘ♡+*#')
        if raw in TAIL_RAW or (fl and len(fl) <= 60 and (fl in TAIL_MARKERS or any(fl.startswith(p) for p in TAIL_PREFIXES))):
            end, cut = i, lines[i]
            break
    body_lines = lines[start:end]
    # 3) bỏ dòng rác, dòng lặp toàn site (giữ cặp nhãn: giá trị), dòng trùng liên tiếp
    out, prev = [], None
    for i, l in enumerate(body_lines):
        after_label = i > 0 and _is_label(body_lines[i - 1])
        if not after_label:
            if JUNK_LINE.match(l) or NOISE_LINE.match(l):
                continue
            if l in boilerplate and not _is_label(l):
                continue
        if l == prev:
            continue
        out.append(l)
        prev = l
    # bỏ nhãn mồ côi do giá trị đi sau đã bị loại
    # 4) tách thông số: "Khóa: giá trị" hoặc "Khóa:" + dòng giá trị
    specs, text, i = [], [], 0
    while i < len(out):
        l = out[i]
        m = re.match(r'^(?:[*•·\-]\s*)?([^:：]{2,50})\s*[:：]\s*(.{1,200})$', l)
        if _is_label(l) and i + 1 < len(out) and not _is_label(out[i + 1]) and len(out[i + 1]) <= 200:
            k, v = l[:-1].strip(' *•·-'), out[i + 1]
            if not SPEC_KEY_BAD.match(k):
                specs.append([k, v])
            i += 2
            continue
        bullet = re.match(r'^[*•·\-–]\s', l)
        if (m and not bullet and not re.match(r'https?$', m.group(1).strip(), re.I) and len(m.group(1).split()) <= 6
                and not (len(m.group(2)) > 60 and m.group(2).rstrip().endswith((';', '.')))):
            k, v = m.group(1).strip(' *•·-'), m.group(2).strip()
            if not SPEC_KEY_BAD.match(k):
                specs.append([k, v])
            i += 1
            continue
        if not _is_label(l):
            text.append(l)
        i += 1
    # bỏ dòng đầu nếu chỉ lặp lại tiêu đề
    while text and keys and fold(text[0]) in keys:
        text.pop(0)
    # gộp thông số trùng khóa
    seen, uniq = set(), []
    for k, v in specs:
        kk = (fold(k), fold(v))
        if kk not in seen:
            seen.add(kk)
            uniq.append([k, v])
    return {'text': '\n'.join(text), 'specs': uniq, 'start': how, 'cut': cut,
            'kept_lines': len(out), 'total_lines': len(lines)}
