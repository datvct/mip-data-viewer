"""Detect and repair contact banners and text overlaid on product photos."""

import cv2
import numpy as np


def blue_corner_url_mask(image, alpha=None):
    """Find a thin blue address with aligned dots near a lower corner."""
    height, width = image.shape[:2]
    start = round(height * .80)
    footer = image[start:]
    hue, saturation, _ = cv2.split(cv2.cvtColor(footer, cv2.COLOR_BGR2HSV))
    blue, green, red = cv2.split(footer.astype(np.int16))
    blue_bias = blue - green
    candidates = (
        (hue >= 103) & (hue <= 135) & (saturation >= 60)
        & (blue - red >= 28)
    )
    # A blue housing can join the letters into one oversized component.
    # Retry with stronger chroma separation while retaining the URL checks.
    mask = None
    for threshold in (20, 40):
        ink = (candidates & (blue_bias >= threshold)).astype(np.uint8)
        mask = _address_lines(ink, height, start, alpha, threshold, channels=(red, green, blue))
        if mask is not None:
            break
    # Cropping and padding can move the URL away from the corner. Only
    # consider inset, faint lettering if it is isolated on a light margin.
    hue, saturation, value = cv2.split(cv2.cvtColor(image, cv2.COLOR_BGR2HSV))
    ink = ((hue >= 95) & (hue <= 135) & (saturation >= 22)
           & (value >= 165)).astype(np.uint8)
    if not ink.any():
        return mask
    extra = _address_lines(ink, height, 0, None, 0, lightness=image.min(axis=2))
    if mask is None:
        return extra
    return mask if extra is None else cv2.bitwise_or(mask, extra)


def _address_lines(ink, height, start, alpha, threshold, *, channels=None, lightness=None):
    width = ink.shape[1]
    # Separate lettering touching a similarly coloured case before grouping.
    # Vertical runs taller than any accepted word belong to the background.
    span = int(height * .071) | 1
    long_runs = cv2.morphologyEx(ink, cv2.MORPH_OPEN,
                                 np.ones((span + 2, 1), np.uint8),
                                 borderType=cv2.BORDER_CONSTANT, borderValue=0)
    ink = cv2.subtract(ink, long_runs)
    _, _, components, _ = cv2.connectedComponentsWithStats(ink)
    # Slanted strokes can leave a wide gap before a baseline dot.
    # Join only for locating lines, keeping the original ink for removal.
    mask = np.zeros((height, width), dtype=np.uint8)
    for divisor in (62, 32):
        join = max(5, (width // divisor) | 1)
        grouped = cv2.morphologyEx(ink, cv2.MORPH_CLOSE, np.ones((3, join), np.uint8))
        _, _, lines, _ = cv2.connectedComponentsWithStats(grouped)
        _mark_address_lines(mask, lines, ink, start, alpha, components, channels, lightness)
        if mask.any():
            break
    if mask.any():
        padding = max(3 if threshold > 20 else 2, round(width / 260))
        kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (2 * padding + 1,) * 2)
        mask = cv2.morphologyEx(mask, cv2.MORPH_CLOSE, np.ones((1, 3*padding+1), np.uint8))
        return cv2.dilate(mask, kernel) * 255
    return None


def _mark_address_lines(mask, lines, ink, start, alpha, components, channels, lightness):
    height, width = mask.shape
    for x, y, w, h, _ in lines[1:]:
        at_corner = x <= .09 * width or x + w >= .91 * width
        translucent = False
        if alpha is not None:
            region = np.s_[y:y+h, x:x+w]
            values = alpha[start:][region][ink[region] != 0]
            translucent = (values.size > 0 and np.median(values) < 210
                           and start + y > .88 * height)
        min_height = max(6, w / 24)
        isolated = lightness is not None
        if not ((at_corner or translucent or isolated)
                and (.10 if isolated else .19) * width <= w <= .60 * width
                and min_height <= h <= .071 * height
                and w >= 7 * h):
            continue
        if isolated:
            pad = max(3, h // 3)
            region = lightness[max(0, y-pad):y+h+pad, max(0, x-pad):x+w+pad]
            # Exclude product panels and multi-line labels.
            if (region < 225).mean() > .35 or region.min() < 90:
                continue
            surround = (ink[y:y+h, x:x+w] == 0)
            if not surround.any() or np.percentile(
                lightness[y:y+h, x:x+w][surround], 5
            ) < 235:
                continue
            glyphs = sum(1 for cx, cy, cw, ch, _ in components[1:]
                         if x <= cx < x+w and y <= cy < y+h and ch >= .5*h)
            if glyphs < 6:
                continue
        baseline_slack = .34 if translucent or isolated else .18
        dots = [
            (dot_x, dot_y + dot_h)
            for dot_x, dot_y, dot_w, dot_h, area in components[1:]
            if x < dot_x < x + w and abs(dot_y + dot_h - y - h) <= max(2, baseline_slack * h)
            and .10 * h <= min(dot_w, dot_h) <= max(dot_w, dot_h) <= .43 * h
            and max(dot_w, dot_h) <= 1.8 * min(dot_w, dot_h)
            and area >= .42 * dot_w * dot_h
        ]
        if not any(.12 * w <= b - a <= .65 * w and abs(ay - by) <= 2
                   for a, ay in dots for b, by in dots):
            continue
        mask[start + y:start + y + h, x:x + w] = ink[y:y + h, x:x + w]
        if isolated:
            continue
        red, green, blue = channels
        # Warm packaging can neutralize the first or last blue character.
        # Follow a nearby dark stroke only at the confirmed text baseline.
        for a, b in ((max(0, x-h), x), (x+w, min(width, x+w+h))):
            if a >= b:
                continue
            region = np.s_[y:y+h, a:b]
            # Blue blended over orange/yellow can remain red-dominant.
            # Look for a local drop in red-blue contrast at the letter edge.
            above = np.s_[max(0, y-h):y, a:b]
            if y > 0:
                baseline = np.median(red[above] - blue[above], axis=0)
                mixed = ((baseline > 100) & (red[region] - blue[region] < baseline * .6)
                         & (green[region] < 175) & (blue[region] > 50))
                near = mixed[:, -h//2:] if b == x else mixed[:, :h//2]
                if near.sum() >= .03 * h * h:
                    if b == x:
                        mask[start+y+h//5:start+y+h, x-h//2:x+h] = 1
                    else:
                        mask[start+y+h//5:start+y+h, a-h:a+h//2] = 1
            neutral = (np.abs(red[region]-blue[region]) < 95)
            letters = neutral & (green[region] < 170) & (green[region] > 60)
            _, ids, stats, _ = cv2.connectedComponentsWithStats(letters.astype(np.uint8))
            for i, (cx, cy, cw, ch, area) in enumerate(stats[1:], 1):
                gap = b-a-cx-cw if b == x else cx
                if (gap <= h*.2 and .4*h < ch < .94*h and cy+ch >= .8*h
                        and .15*h < cw and area < .94*cw*ch):
                    mask[start+y+h//4:start+y+h, a+cx:a+cx+cw+h//2] = 1


def inset_contact_strip_mask(image):
    """Find faded contact text next to a blue tile above the bottom margin."""
    height, width = image.shape[:2]
    start = round(height * .66)
    end = round(height * .80)
    if end - start < 12:
        return None
    footer = image[start:]
    tint = footer[:, :, 0].astype(np.int16) - footer[:, :, 2]
    gray = cv2.cvtColor(footer, cv2.COLOR_BGR2GRAY)
    for level in (21, 30):
        _, _, tiles, _ = cv2.connectedComponentsWithStats((tint >= level).astype(np.uint8))
        for x, y, w, h, count in tiles[1:]:
            if not (0 < y < end - start and .035 * height <= h <= .075 * height
                    and .70 * h <= w <= 1.20 * h and count >= .65 * w * h):
                continue
            left = x + w
            right = min(width, left + 5 * h)
            if right - left < 3.6 * h or y + h >= len(footer):
                continue
            band = gray[y:y + h, left:right]
            kernel_size = max(3, (h // 5) | 1)
            kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (kernel_size, kernel_size))
            strokes = cv2.morphologyEx(band, cv2.MORPH_BLACKHAT, kernel)
            for contrast in (14, 11, 17):
                span = aligned_glyph_span((strokes >= contrast).astype(np.uint8), h, right - left)
                if span is None or span[0] > .5 * h:
                    continue
                tail = left + span[1]
                if not .23 * width <= tail - x <= .48 * width:
                    continue
                text_top = y + round(.36 * h)
                text_bottom = y + h
                inside = tint[text_top:text_bottom, left:tail]
                below = tint[text_bottom:text_bottom + max(2, h // 5), left:tail]
                if not below.size or np.median(inside) - np.median(below) < 5:
                    continue
                mask = np.zeros((height, width), dtype=np.uint8)
                margin = max(2, round(h * .13))
                mask[start + y - margin:start + y + h + margin, max(0, x - margin):left + margin] = 255
                mask[start + text_top:start + text_bottom + margin, left:tail + margin] = 255
                return mask
    return None


def footer_banner_mask(image):
    """Find an isolated, light strip of printed text near a lower corner."""
    height, width = image.shape[:2]
    start = round(height * .76)
    footer = image[start:]
    if min(footer.shape[:2]) < 12:
        return None

    _, saturation, value = cv2.split(cv2.cvtColor(footer, cv2.COLOR_BGR2HSV))
    gray = cv2.cvtColor(footer, cv2.COLOR_BGR2GRAY).astype(np.float32)
    kernel = cv2.getStructuringElement(cv2.MORPH_RECT, (max(3, width // 30), max(3, height // 60)))
    for level in (205, 185, 225):
        light = ((value >= level) & (saturation <= 50)).astype(np.uint8)
        filled = cv2.morphologyEx(light, cv2.MORPH_CLOSE, kernel)
        contours, _ = cv2.findContours(filled, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
        for contour in contours:
            x, y, w, h = cv2.boundingRect(contour)
            if not (
                .2 * width <= w <= .75 * width and max(8, .025 * height) <= h <= .105 * height
                and w >= 4.2 * h and (x <= .08 * width or x + w >= .92 * width)
                and cv2.contourArea(contour) >= .78 * w * h
            ):
                continue
            margin = max(2, round(h / 12))
            if y < margin or y + h + margin > len(footer):
                continue
            above = gray[y - margin:y, x:x + w].mean(axis=0)
            below = gray[y + h:y + h + margin, x:x + w].mean(axis=0)
            band = gray[y:y + h, x:x + w]
            top_edge = band[margin:2 * margin].mean(axis=0) - above
            bottom_edge = band[-2 * margin:-margin].mean(axis=0) - below
            if min(np.mean(top_edge > 28), np.mean(bottom_edge > 28)) < .55:
                continue
            if not has_banner_text(band):
                continue
            left, right = banner_columns(footer, x, y, w, h, margin)
            pad = max(2, round(min(height, width) * .005))
            mask = np.zeros((height, width), dtype=np.uint8)
            mask[max(0, start + y - pad):start + y + h + pad, max(0, left - pad):right + pad] = 255
            return mask
    return None


def has_banner_text(band):
    """Check for a row of glyphs on the strip's light surface."""
    height, width = band.shape
    top, side = height // 8, max(1, round(height / 12))
    content = band[top:-top, side:-side]
    dark = (content < np.percentile(band, 65) - 30).astype(np.uint8)
    return has_aligned_glyphs(dark, height, width)


def has_aligned_glyphs(ink, height, width):
    return aligned_glyph_span(ink, height, width) is not None


def aligned_glyph_span(ink, height, width):
    _, _, stats, _ = cv2.connectedComponentsWithStats(ink)
    glyphs = sorted(
        (x, w, y + h) for x, y, w, h, area in stats[1:]
        if max(3, .18 * height) <= h <= .58 * height and .07 * height <= w <= 1.15 * height
        and area >= max(4, .15 * w * h)
    )
    tolerance = max(1, round(height / 9))
    best = None
    for _, _, baseline in glyphs:
        aligned = [(x, w) for x, w, bottom in glyphs if abs(bottom - baseline) <= tolerance]
        if len(aligned) < 6:
            continue
        left, right = aligned[0][0], max(x + w for x, w in aligned)
        if right - left >= .45 * width and (best is None or right - left > best[1] - best[0]):
            best = left, right
    return best


def translucent_footer_banner(image):
    """Find a footer logo tile followed by a line of thin colored lettering."""
    height, width = image.shape[:2]
    # A padded product photo can have a large blank margin below the strip.
    # Outside the footer require both the colored tile and aligned glyphs.
    bounds = _find_banner(image, round(height * .80))
    if bounds is not None:
        return bounds
    bounds = _find_banner(image, round(height * .48), strict=True)
    if bounds is not None:
        return bounds

    # Elsewhere require a square tile and aligned lettering at two
    # independent tint thresholds before touching a product surface.
    tint = image[:, :, 0].astype(np.int16) - image[:, :, 2]
    candidates = []
    for level in (13, 21, 40):
        box = footer_from_tile(image, (tint >= level).astype(np.uint8), 0)
        if box is None or box[1] >= height * .80:
            continue
        tolerance = max(3, (box[3] - box[1]) * .15)
        for other in candidates:
            if max(abs(a-b) for a, b in zip(box, other)) <= tolerance:
                return other
        candidates.append(box)
    return None


def pale_margin_banner(footer, start):
    """Separate a faded tile from a touching dark product or shadow."""
    height, width = footer.shape[:2]
    tint = footer[:, :, 0].astype(np.int16) - footer[:, :, 2]
    size = max(3, round(width * .014))
    kernel = np.ones((size, size), np.uint8)
    for level in (12, 16, 9, 22):
        ink = ((tint >= level) & (footer[:, :, 2] > 125)).astype(np.uint8)
        tiles = cv2.morphologyEx(ink, cv2.MORPH_OPEN, kernel)
        for x, y, w, h, count in cv2.connectedComponentsWithStats(tiles)[2][1:]:
            if not (.035*width <= h <= .1*width and .72*h <= w <= 1.4*h
                    and count > .65*w*h and y > 0 and y+h < height):
                continue
            for left, right in ((x+w, width), (0, x)):
                length = right-left
                if not 3*h <= length <= 8*h:
                    continue
                area = np.s_[y:y+h, left:right]
                if np.median(footer[area]) < 232:
                    continue
                for contrast in (10, 12, 15, 19, 24):
                    letters = (tint[area] >= contrast).astype(np.uint8)
                    span = aligned_glyph_span(letters, h, length)
                    if span and span[1]-span[0] >= .72*length:
                        pad = max(2, round(h*.08))
                        return (max(0, min(x, left)-pad), start+y-pad,
                                min(width, max(x+w, right)+pad),
                                start+min(height, y+h+pad))
    return None


def _find_banner(image, start, strict=False):
    height, width = image.shape[:2]
    footer = image[start:]
    if min(footer.shape[:2]) < 12:
        return None
    blue, _, red = cv2.split(footer.astype(np.int16))
    ink = (blue - red >= 13).astype(np.uint8)
    kernel = np.ones((1, 2 * max(1, round(width * .016)) + 1), dtype=np.uint8)
    grouped = cv2.morphologyEx(ink, cv2.MORPH_CLOSE, kernel)
    contours, _ = cv2.findContours(grouped, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    for contour in contours:
        x, y, w, h = cv2.boundingRect(contour)
        if not (
            .24 * width <= w <= .70 * width and max(8, .025 * height) <= h <= .10 * height
            and w >= 3.8 * h and (x <= .04 * width or x + w >= .96 * width)
        ):
            continue
        padding = max(2, round(h * .08))
        if y < padding or y + h + padding >= len(footer):
            continue
        band = ink[y:y + h, x:x + w]
        tile_width = round(h * 1.12)
        tile_left = band[:, :tile_width].mean() > band[:, -tile_width:].mean()
        tile = band[:, :tile_width] if tile_left else band[:, -tile_width:]
        text = band[:, tile_width:] if tile_left else band[:, :-tile_width]
        if tile.mean() < .42 or not .04 <= text.mean() <= .34:
            continue
        text_tint = (blue - red)[y:y + h, x:x + w]
        text_tint = text_tint[:, tile_width:] if tile_left else text_tint[:, :-tile_width]
        glyphs = has_aligned_glyphs(text, h, text.shape[1]) or has_aligned_glyphs(
            (text_tint >= 20).astype(np.uint8), h, text.shape[1],
        )
        above = ink[y - padding:y, x:x + w]
        below = ink[y + h:y + h + padding, x:x + w]
        if max(above.mean(), below.mean()) > .10 or not glyphs:
            continue
        left = 0 if x <= .04 * width else max(0, x - padding)
        right = width if x + w >= .96 * width else min(width, x + w + padding)
        return left, start + y - padding, right, start + y + h + padding
    if strict:
        return None
    # JPEG chroma subsampling can break the connection between the tile and its
    # lettering. Look for the same layout in local brightness contrast.
    tint = blue - red
    for tile_ink in (ink, (tint >= 21).astype(np.uint8), (tint >= 40).astype(np.uint8)):
        banner = footer_from_tile(footer, tile_ink, start)
        if banner is not None:
            return banner
    banner = footer_from_horizontal_edges(footer, ink, start)
    if banner is not None:
        return banner
    banner = pale_margin_banner(footer, start)
    if banner is not None:
        return banner
    # A faint blue overlay on warm wood can appear almost neutral after blending.
    return footer_from_tile(footer, (tint >= 0).astype(np.uint8), start, faint_tint=tint)


def footer_from_horizontal_edges(footer, ink, start):
    """Find a caption strip on a background that is already strongly colored."""
    height, width = start + len(footer), footer.shape[1]
    margin = max(2, round(min(height, width) * .004))
    gray = cv2.cvtColor(footer, cv2.COLOR_BGR2GRAY).astype(np.float32)
    smooth = cv2.blur(gray, (max(3, width // 100), margin))
    change = smooth[margin:] - smooth[:-margin]
    tint = footer[:, :, 0].astype(np.float32) - footer[:, :, 2]
    color_regions = [
        cv2.connectedComponentsWithStats(layer)[2]
        for layer in (ink, (tint >= 21).astype(np.uint8))
    ]
    for mirrored in (False, True):
        edges = change[:, ::-1] if mirrored else change
        light = gray[:, ::-1] if mirrored else gray
        color = tint[:, ::-1] if mirrored else tint
        profile = np.median(edges[:, -round(width * .32):], axis=1)
        starts = sorted(np.flatnonzero(profile > 12).tolist(), key=profile.__getitem__, reverse=True)[:8]
        for top in starts:
            lo, hi = top + round(height * .035), min(len(edges), top + round(height * .105))
            if lo >= hi:
                continue
            # Product seams may be stronger than the lower overlay boundary.
            # Test distinct local valleys, requiring support across the strip.
            valleys = [row for row in range(lo, hi) if profile[row] <= -12
                       and profile[row] == profile[max(0, row-margin):row+margin+1].min()]
            for bottom in sorted(valleys, key=profile.__getitem__):
                supported = first_strip_column(edges, top, bottom)
                if supported is None:
                    continue
                first = max(0, supported - (bottom - top))
                if not .24 * width <= width - first <= .70 * width:
                    continue
                upper = top + margin // 2
                lower = bottom + margin // 2
                if not stripe_has_text(light[upper:lower, first:]):
                    continue
                padding = max(2, round((lower - upper) * .09))
                first = strip_start(color, upper, lower, first, supported)
                for regions in color_regions:
                    first = extend_strip_to_tile(regions, first, upper, lower, width, mirrored)
                # A textured background may shift the projected tile by its
                # entire width. Find two vertical seams one tile apart.
                band = footer[upper:lower].astype(np.float32)
                if mirrored:
                    band = band[:, ::-1]
                jumps = np.median(np.linalg.norm(np.diff(band, axis=1), axis=2), axis=0)
                size = lower - upper
                seams = np.flatnonzero(jumps > 30) + 1
                pairs = [(min(jumps[a-1], jumps[b-1]), a)
                         for a in seams if abs(a-first) <= size*1.2
                         for b in seams if .9*size <= b-a <= 1.17*size]
                if pairs:
                    first = int(max(pairs)[1])
                elif profile[top] <= 18 or profile[bottom] >= -18:
                    continue
                left, right = max(0, first - padding), width
                if mirrored:
                    left, right = width - right, width - left
                return (left, max(start, start + upper - padding),
                        right, min(height, start + lower + padding))
    return None


def extend_strip_to_tile(regions, first, top, bottom, width, mirrored):
    """Include the logo when it shares a colored region with the entire strip."""
    height = bottom - top
    tolerance = max(2, round(height * .16))
    for x, y, w, h, area in regions[1:]:
        edge = width - x - w if mirrored else x
        if (
            0 < first - edge <= 1.2 * height and width - edge <= .70 * width
            and edge + w >= .96 * width and area >= .62 * w * h
            and abs(y - top) <= tolerance and abs(y + h - bottom) <= tolerance
        ):
            first = int(edge)
    return first


def footer_tile_residue(original, result, bounds):
    """Check for unchanged pieces of the detected logo after lettering disappears."""
    left, top, right, bottom = bounds
    height = bottom - top
    margin = max(1, round(height * .11))
    width = min(right - left, round(height * 1.10))
    x = right - width if left == 0 else left
    y = top + margin
    region = np.s_[y:bottom - margin, x:x + width]
    source = original[region].astype(np.int16)
    remaining = result[region].astype(np.int16)
    tint = source[:, :, 0] - source[:, :, 2]
    blue = tint >= 28
    if np.count_nonzero(blue) < .16 * blue.size and bottom + margin <= len(original):
        adjacent = original[bottom:bottom + margin, x:x + width].astype(np.int16)
        backdrop = np.median(adjacent[:, :, 0] - adjacent[:, :, 2], axis=0)
        blue = (tint >= 0) & (tint - backdrop >= 12)
    unchanged = np.max(np.abs(remaining - source), axis=2) <= 12
    if np.count_nonzero(blue & unchanged) < max(20, .16 * blue.size):
        return None
    points = cv2.findNonZero((blue & unchanged).astype(np.uint8))
    match_x, match_y, match_width, match_height = cv2.boundingRect(points)
    return x + match_x, y + match_y, x + match_x + match_width, y + match_y + match_height


def footer_text_residue(original, result, bounds):
    """Look for aligned letters at their original positions, even without the tile."""
    left, top, right, bottom = bounds
    height = bottom - top
    tile_width = min(round(height * 1.10), (right - left) // 3)
    if left == 0:
        right -= tile_width
    else:
        left += tile_width
    region = np.s_[top:bottom, left:right]
    source = cv2.cvtColor(original[region], cv2.COLOR_BGR2GRAY)
    remaining = cv2.cvtColor(result[region], cv2.COLOR_BGR2GRAY)
    size = max(3, round(height * .27)) | 1
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (size, size))
    first = cv2.morphologyEx(source, cv2.MORPH_BLACKHAT, kernel)
    second = cv2.morphologyEx(remaining, cv2.MORPH_BLACKHAT, kernel)
    same = cv2.absdiff(source, remaining) <= 18
    for contrast in (18, 27, 45):
        strokes = ((first >= contrast) & (second >= contrast) & same).astype(np.uint8)
        span = aligned_glyph_span(strokes, height, right - left)
        if span is not None:
            return left + int(span[0]), top, left + int(span[1]), bottom
    return None


def first_strip_column(edges, top, bottom):
    """Require two aligned boundaries that run across most of the caption."""
    support = (edges[top] > 10) & (edges[bottom] < -10)
    width = len(support)
    if np.mean(support[-round(width * .20):]) < .65:
        return None
    smooth = cv2.blur(
        support[None, :].astype(np.float32), (max(3, width // 55), 1),
    )[0]
    positions = np.flatnonzero(smooth > .60)
    return int(positions[0]) if positions.size else None


def strip_start(tint, top, bottom, projected, supported):
    """Locate the edge of the blue tile, even if the background is already blue."""
    margin = max(2, round((bottom - top) * .15))
    step = max(2, margin // 2)
    start = max(step, projected - margin)
    stop = min(tint.shape[1] - step, supported)
    if start >= stop:
        return projected
    difference = tint[:, start + step:stop + step] - tint[:, start - step:stop - step]
    jump = np.median(difference[top + margin:bottom - margin], axis=0)
    above = np.median(difference[max(0, top - 2 * margin):top - 1], axis=0) if top > 1 else 0
    below = np.median(difference[bottom + 1:bottom + 2 * margin], axis=0)
    jump -= np.maximum(0, np.maximum(above, below))
    edge = int(np.argmax(jump))
    return start + edge if jump[edge] >= 14 else projected


def stripe_has_text(band):
    height, width = band.shape
    if width < 3.5 * height:
        return False
    size = max(3, round(height * .32)) | 1
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (size, size))
    text = cv2.morphologyEx(band.astype(np.uint8), cv2.MORPH_BLACKHAT, kernel)
    return any(
        has_aligned_glyphs((text >= level).astype(np.uint8), height, width)
        for level in (24, 34, 48)
    )


def footer_from_tile(footer, ink, start, faint_tint=None):
    height, width = start + len(footer), footer.shape[1]
    gray = cv2.cvtColor(footer, cv2.COLOR_BGR2GRAY)
    tint = footer[:, :, 0].astype(np.int16) - footer[:, :, 2]
    _, _, tiles, _ = cv2.connectedComponentsWithStats(ink)
    for x, y, w, h, count in tiles[1:]:
        if not (
            max(7, .035 * height) <= h <= .105 * height
            and .65 * h <= w <= 1.55 * h and count >= .55 * w * h
        ):
            continue
        margin = max(2, round(h * .10))
        if y < margin or y + h + margin >= len(footer):
            continue
        if faint_tint is not None:
            tile = faint_tint[y + margin:y + h - margin, x:x + w]
            below = faint_tint[y + h + 1:y + h + margin, x:x + w]
            if np.median(tile) - np.median(below) < 12:
                continue
        # A wide right-aligned strip can start with its tile left of image center.
        for direction in (True, False):
            strip = gray[:, x + w:] if direction else gray[:, :x][:, ::-1]
            color = tint[:, x + w:] if direction else tint[:, :x][:, ::-1]
            if not 2.6 * h <= strip.shape[1] <= 9 * h:
                continue
            text_width = footer_text_width(strip, y, h, margin, color)
            if text_width is None:
                continue
            span = w + text_width
            if not .24 * width <= span <= .70 * width or span < 3.8 * h:
                continue
            end = min(strip.shape[1], text_width + max(margin, round(h * .36)))
            left = max(0, x - margin) if direction else x - end
            right = x + w + end if direction else min(width, x + w + margin)
            return int(left), int(start + y - margin), int(right), int(start + y + h + margin)
    return None


def footer_text_width(strip, y, height, margin, tint):
    """Confirm a narrow line of glyphs bracketed by two light strip edges."""
    middle = strip[y:y + height]
    size = max(3, round(height * .32)) | 1
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (size, size))
    strokes = cv2.morphologyEx(middle, cv2.MORPH_BLACKHAT, kernel)
    spans = [
        aligned_glyph_span((strokes >= contrast).astype(np.uint8), height, middle.shape[1])
        for contrast in (17, 22, 26, 36, 48, 60)
    ]
    right = max((span[1] for span in spans if span is not None and span[0] <= height * .8), default=0)
    if not right:
        return None
    thickness = max(2, margin // 2)
    light = strip_edges(strip[:, :right], y, height, margin, thickness, 2)
    if light.mean() >= .40:
        return right
    blue_ink = has_aligned_glyphs((tint[y:y + height, :right] >= 36).astype(np.uint8), height, right)
    colored = strip_edges(tint[:, :right], y, height, margin, thickness, 6)
    if not blue_ink or colored.mean() < .40:
        return None
    return right


def strip_edges(strip, y, height, margin, thickness, threshold):
    top = strip[y + thickness:y + 2 * thickness].mean(axis=0) - strip[y - margin:y].mean(axis=0)
    bottom = y + height
    end = strip[bottom - 2 * thickness:bottom - thickness].mean(axis=0) - strip[bottom:bottom + margin].mean(axis=0)
    return (top > threshold) & (end > threshold)


def repair_translucent_footer(image, bounds):
    """Rebuild the backdrop and transfer texture from below the banner."""
    if restore_translucent_strip(image, bounds):
        return
    left, top, right, bottom = bounds
    height, width = bottom - top, right - left
    padding = max(4, height // 3)
    start = max(0, left - padding)
    stop = min(image.shape[1], right + padding)
    local_top = max(0, top - padding)
    crop = image[local_top:bottom + padding, start:stop]
    region = np.s_[top - local_top:bottom - local_top, left - start:right - start]
    mask = np.zeros(crop.shape[:2], dtype=np.uint8)
    mask[region] = 255
    repair_text_band(crop, mask)

    donor = image[bottom:bottom + height, start:stop]
    if len(donor) >= 4:
        # Transfer fine grain without copying the outline of nearby objects.
        detail = np.clip(footer_texture(donor, left - start, height, width), -6, 6)
        ys, xs = np.indices((height, width))
        side_distance = np.minimum(
            xs if left else width,
            width - 1 - xs if right < image.shape[1] else width,
        )
        distance = np.minimum(np.minimum(ys, height - 1 - ys), side_distance)
        fade = np.minimum((distance + 1) / max(2, height / 8), 1)[..., None]
        crop[region] = np.clip(np.rint(crop[region] + detail * fade), 0, 255).astype(np.uint8)
    reconnect_footer_edge(image, bounds)


def guide_flat_footer_surface(image, mask, bounds):
    """Continue a smooth surface visible above and beside an opaque footer."""
    left, top, right, bottom = bounds
    # Orient the banner with its inner edge on the left.
    if left == 0 and right < image.shape[1]:
        width = image.shape[1]
        image, mask = image[:, ::-1], mask[:, ::-1]
        left, right = width - right, width
    height = bottom - top
    margin = max(4, height // 8)
    if left < margin or top < margin or right - left < height:
        return False
    corner = image[top - margin:top, left - margin:left].astype(np.float32)
    origin = np.median(corner, axis=(0, 1))
    if np.percentile(np.max(np.abs(corner - origin), axis=2), 90) > 9:
        return False

    above = image[top - margin:top, left:left + height].astype(np.float32)
    side = image[top:bottom, left - margin:left].astype(np.float32)
    rows = flat_surface_extent(side, origin, axis=1)
    columns = flat_surface_extent(above, origin, axis=0)
    if rows < height * .20 or columns < height * .35:
        return False

    # Stop at the first change of surface so the inpainting can follow the edge.
    row_colors = np.median(side[:rows], axis=1)[:, None]
    column_colors = np.median(above[:, :columns], axis=0)
    patch = np.clip(np.rint(row_colors + column_colors - origin), 0, 255)
    region = np.s_[top:top + rows, left:left + columns]
    image[region] = patch.astype(np.uint8)
    mask[region] = 0
    return True


def flat_surface_extent(reference, origin, axis):
    difference = np.max(np.abs(reference - origin), axis=2)
    changes = np.flatnonzero(np.percentile(difference, 75, axis=axis) > 13)
    return int(changes[0]) if len(changes) else reference.shape[1 - axis]


def restore_translucent_strip(image, bounds, repair=None):
    """Recover pixels visible through a translucent footer before inpainting."""
    left, top, right, bottom = bounds
    height, width = bottom - top, right - left
    margin = max(3, height // 12)
    if height < 22 or top < margin or bottom + margin > len(image):
        return False
    mirrored = left == 0
    if not mirrored and right != image.shape[1]:
        return False
    view = image[top - margin:bottom + margin, left:right]
    if mirrored:
        view = view[:, ::-1]
    if repair is not None:
        repair = repair[top:bottom, left:right]
        if mirrored:
            repair = repair[:, ::-1]
    if restore_stable_strip(image, bounds, view, margin, repair):
        return True
    context = (image[top:bottom, right:right + margin] if mirrored
               else image[top:bottom, max(0, left - margin):left])
    return restore_crossing_strip(view[margin:-margin], context, repair)


def restore_stable_strip(image, bounds, view, margin, repair):
    mirrored = bounds[0] == 0
    height = len(view) - 2 * margin
    width = view.shape[1]
    band = view.astype(np.float32)
    before = np.median(band[:margin], axis=0)
    after = np.median(band[-margin:], axis=0)
    difference = np.max(np.abs(before - after), axis=1)
    difference[:height] = np.inf
    stable = difference < 20
    textured = np.count_nonzero(stable) < width * .25
    if textured:
        stable = difference < 32
    if np.count_nonzero(stable) < width * .25:
        return False

    pixels = band[margin:-margin]
    fraction = (np.arange(height, dtype=np.float32)[:, None, None] + .5) / height
    reference = before * (1 - fraction) + after * fraction
    profile = np.median(gray_values((pixels - reference)[:, stable]), axis=1)
    edges = np.diff(profile)
    first = int(np.argmax(edges[:height // 3])) + 1
    last = height - int(np.argmin(edges[-height // 3:][::-1])) - 1
    if min(edges[first - 1], -edges[last - 1]) < 12 or last - first < .65 * height:
        return False
    fit = fit_strip_opacity(pixels, before, after, stable, first, last)
    if fit is None:
        return False
    gain, tint = fit

    # The logo tile and the text strip have different opacity.
    lead = tile_end(pixels, first, last)
    if lead is None:
        return False
    restored = unblend_strip(pixels, reference, stable, first, last, gain, tint)
    text_pixels = restored[:, lead:]
    strokes = strip_letter_mask(
        pixels[:, lead:], text_pixels, reference[:, lead:], first, last, use_chroma=textured,
    )
    if not np.any(strokes):
        return False
    if repair is not None:
        repair[:, lead:] = strokes * 255
    if textured:
        # The letter strokes cross detailed surfaces. Interpolating entire rows
        # here stretches the product's texture along the height of the strip.
        view[margin:-margin, lead:] = cv2.inpaint(text_pixels, strokes, 3, cv2.INPAINT_NS)
    else:
        view[margin:-margin, lead:] = fill_strip_letters(text_pixels, strokes)
    if repair is not None and np.median(difference[height:]) > 25:
        repair[first:last, :lead] = 255
    repair_footer_tile(image, bounds, lead, first, last, mirrored, textured=textured)
    return True


def restore_crossing_strip(view, context, repair):
    """Estimate opacity across each seam when the strip crosses a product edge."""
    pixels = view.astype(np.float32)
    height, width = pixels.shape[:2]
    if width < 2 * height:
        return False
    # JPEG spreads a seam over several rows, especially on pale surfaces.
    offset = max(2, round(height * .035))
    light = gray_values(pixels[:, height:])
    steps = np.median(light[2 * offset:] - light[:-2 * offset], axis=1)
    span = height // 4
    first = int(np.argmax(steps[:span])) + offset
    last = len(steps) - 1 - int(np.argmin(steps[-span:][::-1])) + offset
    strength = min(steps[first - offset], -steps[last - offset])
    if strength < 10 or last - first < .65 * height:
        return False
    # Pin each broad transition to its strongest individual row.
    gradient = np.median(np.diff(light, axis=0), axis=1)
    first += int(np.argmax(gradient[first-offset:first+offset])) - offset + 1
    last += int(np.argmin(gradient[last-offset:last+offset])) - offset + 1
    if first < offset or last + offset > height:
        return False
    outside = pixels[[first - offset, last + offset - 1], height:]
    inside = pixels[[first + offset, last - offset - 1], height:]
    fit = fit_overlay_samples(outside.reshape(-1, 3), inside.reshape(-1, 3))
    if fit is None:
        return False
    gain, tint = fit
    # Locate the tile boundary by the persistent color change across rows.
    band = pixels[first:last]
    changes = np.median(np.linalg.norm(np.diff(band, axis=1), axis=2), axis=0)
    start = (last - first) // 2
    stop = round((last - first) * 1.4)
    lead = start + int(np.argmax(changes[start:stop])) + 1
    if changes[lead - 1] < 20:
        return False
    restored = pixels.copy()
    restored[first:last, lead:] = (band[:, lead:] - tint) / gain
    restored = np.clip(np.rint(restored), 0, 255).astype(np.uint8)
    strokes = strip_letter_mask(pixels, restored, None, first, last, use_chroma=True)
    # Faint ink can be almost neutral after JPEG compression.
    if gain > .6:
        size = max(5, round(height * .22)) | 1
        light = gray_values(pixels)
        kernel = np.ones((size, size), np.uint8)
        dark = cv2.morphologyEx(light, cv2.MORPH_CLOSE, kernel) - light
        blue = pixels[:, :, 0] - pixels[:, :, 2]
        ink = (dark > 9) & (blue > 2) & (light > 95)
        ink[:first + height // 5] = False
        ink[last - height // 5:] = False
        strokes |= cv2.dilate(ink.astype(np.uint8), np.ones((3, 3), np.uint8))
    if not strokes[:, lead:].any():
        return False
    strokes[:, :lead + 1] = 0
    if repair is not None:
        repair[:] = strokes * 255
    for edge in (first, last):
        strokes[edge - 1:edge + 1] = 1
    repaired = cv2.inpaint(restored, strokes, 3, cv2.INPAINT_NS)
    # A horizontal product edge can still be visible through the darker tile.
    # Keep the two surfaces separate when filling the tile.
    tile = gray_values(band[:, :lead])
    profile = np.median(tile, axis=1)
    jumps = np.diff(profile)
    edge = offset + int(np.argmax(np.abs(jumps[offset:-offset]))) + 1
    split = first + edge
    rows = [0, height]
    if abs(jumps[edge - 1]) > 24:
        rows.insert(1, split)
    tile_start = int(np.argmax(changes[:max(1, lead // 5)]))
    if changes[tile_start] < 40:
        tile_start = 0
    strokes.fill(0)
    strokes[first - 1:last + 1, tile_start:lead + 1] = 1
    for y0, y1 in zip(rows, rows[1:]):
        patch = cv2.inpaint(repaired[y0:y1], strokes[y0:y1], 3, cv2.INPAINT_NS)
        repaired[y0:y1, :lead + 1] = patch[:, :lead + 1]
    # Extend horizontal surfaces only where the two sides agree.
    if context.shape[1]:
        left = np.median(context, axis=1)
        right = np.median(repaired[:, lead+3:lead+8], axis=1)
        same = np.max(np.abs(left - right), axis=1) < 22
        weights = np.linspace(0, 1, lead + 2)[:, None]
        repaired[same, :lead+2] = (left[same, None] * (1 - weights)
                                  + right[same, None] * weights)
    view[:] = repaired
    return True


def gray_values(pixels):
    return pixels @ np.array([.114, .587, .299], dtype=np.float32)


def fit_strip_opacity(pixels, before, after, stable, first, last):
    padding = max(2, (last - first) // 12)
    reference = np.concatenate((before[stable], after[stable]))
    observed = np.concatenate((
        np.median(pixels[first + padding:first + 2 * padding, stable], axis=0),
        np.median(pixels[last - 2 * padding:last - padding, stable], axis=0),
    ))
    return fit_overlay_samples(reference, observed)


def fit_overlay_samples(reference, observed):
    for _ in range(3):
        centered = reference - reference.mean(axis=0)
        spread = np.sum(centered ** 2)
        if spread < len(reference) * 40:
            return None
        gain = float(np.sum(centered * (observed - observed.mean(axis=0))) / spread)
        tint = np.median(observed - gain * reference, axis=0)
        inliers = np.max(np.abs(observed - gain * reference - tint), axis=1) < 12
        if np.count_nonzero(inliers) < .55 * len(reference):
            return None
        reference, observed = reference[inliers], observed[inliers]
    return (gain, tint) if .30 <= gain <= .85 and np.min(tint) >= 25 else None


def tile_end(pixels, first, last):
    height = last - first
    profile = np.median(gray_values(pixels[first + height // 8:first + height // 3]), axis=0)
    step = max(2, height // 14)
    start, stop = height // 2, min(len(profile) - step, round(height * 1.4))
    changes = profile[start + step:stop + step] - profile[start - step:stop - step]
    if changes.size == 0 or np.max(changes) < 20:
        return None
    return start + int(np.argmax(changes)) + step


def unblend_strip(pixels, reference, stable, first, last, gain, tint):
    delta = gray_values(((gain - 1) * reference + tint)[:, stable])
    measured = gray_values((pixels - reference)[:, stable])
    opacity = np.clip(np.quantile(measured / np.maximum(delta, 20), .64, axis=1), 0, 1.1)
    opacity[opacity < .06] = 0
    scale = (1 + opacity[:, None, None] * (gain - 1)).astype(np.float32)
    offsets = np.median((pixels - scale * reference)[:, stable], axis=1)
    start_text = first + max(4, round((last - first) * .19))
    stop_text = last - max(3, round((last - first) * .12))
    offsets[start_text:stop_text] = tint
    scale[start_text:stop_text] = gain
    restored = (pixels - offsets[:, None, :]) / scale
    for edge in (first, last):
        radius = max(1, round((last - first) * .024))
        if edge - radius < 1 or edge + radius >= len(restored):
            continue
        blend = np.linspace(0, 1, 2 * radius + 2, dtype=np.float32)[1:-1, None, None]
        restored[edge - radius:edge + radius] = (
            restored[edge - radius - 1] * (1 - blend) + restored[edge + radius] * blend
        )
    return np.clip(np.rint(restored), 0, 255).astype(np.uint8)


def strip_letter_mask(pixels, restored, reference, first, last, use_chroma=False):
    height = last - first
    light = gray_values(pixels)
    size = max(3, round(height * .26)) | 1
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (size, size))
    dark = cv2.morphologyEx(light, cv2.MORPH_CLOSE, kernel) - light
    if use_chroma:
        tint = pixels[:, :, 0] - pixels[:, :, 2]
        strokes = (dark > 5) & (tint - cv2.morphologyEx(tint, cv2.MORPH_OPEN, kernel) > 8)
    else:
        strokes = (dark > 7) & (gray_values(reference) - gray_values(restored) > 9)
    strokes[:first + round(height * .19)] = False
    strokes[last - round(height * .12):] = False
    size = max(3, round(height * .07)) | 1
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (size, size))
    return cv2.dilate(strokes.astype(np.uint8), kernel)


def fill_strip_letters(restored, strokes):
    """Follow local edges where letters interrupt the visible background."""
    rows = np.flatnonzero(strokes.any(axis=1))
    top, bottom = int(rows[0]) - 1, int(rows[-1]) + 1
    if top < 0 or bottom >= len(restored):
        return cv2.inpaint(restored, strokes, 3, cv2.INPAINT_NS)
    upper, lower = restored[[top, bottom]].astype(np.float32)
    x = np.arange(restored.shape[1])
    limit = min(64, round(len(restored) * .75))
    offsets = np.arange(-limit, limit + 1)
    samples = np.clip(x[None, :] + offsets[:, None], 0, len(x) - 1)
    differences = np.abs(upper[None, :] - lower[samples]).mean(axis=2)
    costs = cv2.blur(differences, (max(5, len(restored) // 5) | 1, 1)) + .23 * np.abs(offsets[:, None])
    shifts = offsets[np.argmin(costs, axis=0)].astype(np.float32)
    shifts = cv2.medianBlur(shifts[None, :], 5)[0]
    ys, xs = np.indices((bottom - top + 1, len(x)), dtype=np.float32)
    fraction = ys / np.float32(bottom - top)
    zeros = np.zeros_like(fraction)
    before = cv2.remap(upper[None], xs - shifts * fraction, zeros, cv2.INTER_LINEAR, borderMode=cv2.BORDER_REPLICATE)
    after = cv2.remap(lower[None], xs + shifts * (1 - fraction), zeros, cv2.INTER_LINEAR, borderMode=cv2.BORDER_REPLICATE)
    blended = np.rint(before * (1 - fraction[..., None]) + after * fraction[..., None]).astype(np.uint8)
    selected = strokes[top:bottom + 1] != 0
    restored[top:bottom + 1][selected] = blended[selected]
    return restored


def repair_footer_tile(image, bounds, lead, first, last, mirrored, textured=False):
    left, top, right, bottom = bounds
    margin = max(4, (bottom - top) // 5)
    padding = max(2, margin // 4)
    start, stop = max(0, left - margin), min(image.shape[1], right + margin)
    crop = image[top - padding:bottom + padding, start:stop]
    if mirrored:
        crop = crop[:, ::-1]
    side = stop - right if mirrored else left - start
    mask = np.zeros(crop.shape[:2], dtype=np.uint8)
    start_row = max(padding, first)
    stop_row = min(len(crop) - padding, last + 2 * padding + 1)
    mask[start_row:stop_row, side:side + lead] = 255
    if textured:
        crop[:] = cv2.inpaint(crop, mask, max(2, padding), cv2.INPAINT_NS)
    else:
        repair_text_band(crop, mask)


def reconnect_footer_edge(image, bounds):
    """Continue a strong background edge through the masked strip."""
    left, top, right, bottom = bounds
    height, width = bottom - top, right - left
    step = max(2, round(height * .07))
    if width <= 2 * step or top < 1 or bottom >= len(image):
        return
    sample_rows = image[[top - 1, bottom], left:right]
    light = cv2.cvtColor(sample_rows, cv2.COLOR_BGR2GRAY).astype(np.float32)
    light = cv2.blur(light, (3, 1))
    jumps = light[:, 2 * step:] - light[:, :-2 * step]
    points = np.argmax(np.abs(jumps), axis=1)
    before, after = jumps[np.arange(2), points]
    x0, x1 = points + step
    offset = int(x1 - x0)
    if before * after <= 0 or min(abs(before), abs(after)) < 45 or not 1 <= abs(offset) <= 1.7 * height:
        return
    # Sample the adjacent rows along the edge direction so light and dark
    # backdrops do not bleed into each other during interpolation.
    ys, xs = np.indices((height, width), dtype=np.float32)
    fraction = (ys + 1) / (height + 1)
    zeros = np.zeros_like(xs)
    upper = cv2.remap(sample_rows[:1], xs - fraction * offset, zeros, cv2.INTER_LINEAR, borderMode=cv2.BORDER_REPLICATE)
    lower = cv2.remap(sample_rows[1:], xs + (1 - fraction) * offset, zeros, cv2.INTER_LINEAR, borderMode=cv2.BORDER_REPLICATE)
    joined = upper * (1 - fraction[..., None]) + lower * fraction[..., None]
    # Blend away from the transition, where the ordinary texture repair suffices.
    distance = np.maximum(np.maximum(min(x0, x1) - xs, xs - max(x0, x1)), 0)
    weight = np.clip(1.6 - distance / max(2, height * .22), 0, 1)[..., None]
    patch = image[top:bottom, left:right]
    patch[:] = np.rint(patch * (1 - weight) + joined * weight).astype(np.uint8)


def footer_texture(donor, offset, height, width):
    gray = cv2.cvtColor(donor, cv2.COLOR_BGR2GRAY).astype(np.float32)
    gx = cv2.Sobel(gray, cv2.CV_32F, 1, 0)
    gy = cv2.Sobel(gray, cv2.CV_32F, 0, 1)
    window = (max(3, height | 1), 1)
    cross = cv2.blur((gx * gy).sum(axis=0, keepdims=True), window)
    horizontal = cv2.blur((gx ** 2).sum(axis=0, keepdims=True), window)
    slope = np.clip(-cross / np.maximum(horizontal, 1), -.65, .65)[:, offset:offset + width]
    detail = donor.astype(np.float32) - cv2.GaussianBlur(donor, (0, 0), max(1, height / 28))
    ys, xs = np.indices((height, width), dtype=np.float32)
    donor_rows = cv2.copyMakeBorder(
        np.arange(len(donor), dtype=np.float32)[:, None],
        0, max(0, height - len(donor)), 0, 0, cv2.BORDER_REFLECT_101,
    )[:height][::-1]
    sample_x = xs + offset + (donor_rows + height - ys) * slope
    sample_y = np.broadcast_to(donor_rows, xs.shape).copy()
    return cv2.remap(detail, sample_x, sample_y, cv2.INTER_LINEAR, borderMode=cv2.BORDER_REFLECT_101)


def banner_columns(footer, x, y, w, h, margin):
    """Include adjoining colored artwork when both horizontal boundaries continue."""
    span = round(h * 1.5)
    start, stop = max(0, x - span), min(footer.shape[1], x + w + span)
    strip = footer[:, start:stop]
    top = strip[y + margin:y + 2 * margin].mean(axis=0) - strip[y - margin:y].mean(axis=0)
    bottom = strip[y + h - 2 * margin:y + h - margin].mean(axis=0) - strip[y + h:y + h + margin].mean(axis=0)
    edges = np.minimum(np.max(np.abs(top), axis=1), np.max(np.abs(bottom), axis=1))
    left_gap = np.flatnonzero(edges[:x - start] < 24)
    right_gap = np.flatnonzero(edges[x + w - start:] < 24)
    left = start + left_gap[-1] + 1 if left_gap.size else start
    right = x + w + right_gap[0] if right_gap.size else stop
    return left, right


def remove_contact_overlay(working, result, x, y, shape):
    """Detect a separate saturated text band that crosses product surfaces."""
    stamp_height, stamp_width = shape
    height, width = working.shape[:2]
    left = max(0, x - stamp_width // 3)
    right = min(width, x + stamp_width * 4 // 3)
    top = max(0, y - stamp_height // 6)
    bottom = min(height, y + stamp_height * 7 // 6)
    source = working[top:bottom, left:right].astype(np.uint8)
    blue, green, red = cv2.split(source.astype(np.int16))
    hue = cv2.cvtColor(source, cv2.COLOR_BGR2HSV)[:, :, 0]
    ink = (hue >= 98) & (hue <= 135) & (blue - green >= 25) & (blue - red >= 35)
    unit = max(height, width) / 600
    kernel = cv2.getStructuringElement(
        cv2.MORPH_RECT, (2 * max(1, round(5 * unit)) + 1, 3),
    )
    bands = cv2.morphologyEx(ink.astype(np.uint8), cv2.MORPH_CLOSE, kernel)
    _, labels, components, _ = cv2.connectedComponentsWithStats(bands)
    mask = np.zeros(source.shape[:2], dtype=np.uint8)
    for label, (bx, by, bw, bh, area) in enumerate(components[1:], start=1):
        if not (stamp_width * 0.30 <= bw and 0.06 * stamp_height <= bh <= 0.34 * stamp_height):
            continue
        if bw < 3.5 * bh or area < 0.38 * bw * bh:
            continue
        if not crosses_surfaces(source, bx, by, bw, bh, unit):
            continue
        contours, _ = cv2.findContours(
            (labels == label).astype(np.uint8), cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE,
        )
        cv2.drawContours(mask, contours, -1, 255, cv2.FILLED)
    if not mask.any():
        return

    diameter = 2 * max(2, round(4 * unit)) + 1
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (diameter, diameter))
    mask = cv2.dilate(mask, kernel)
    result_height, result_width = result.shape[:2]
    left, right = round(left * result_width / width), round(right * result_width / width)
    top, bottom = round(top * result_height / height), round(bottom * result_height / height)
    mask = cv2.resize(mask, (right - left, bottom - top), interpolation=cv2.INTER_NEAREST)
    repair_text_band(result[top:bottom, left:right], mask)


def crosses_surfaces(source, x, y, width, height, unit):
    """Reject labels whose surrounding pixels belong to a uniform surface."""
    margin = max(3, round(8 * unit))
    gap = max(1, margin // 2)
    if y < margin or y + height + margin > source.shape[0]:
        return False
    gray = cv2.cvtColor(source[:, x:x + width], cv2.COLOR_BGR2GRAY)
    reference = np.concatenate((
        gray[y - margin:y - gap],
        gray[y + height + gap:y + height + margin],
    ))
    low, high = np.percentile(reference.mean(axis=0), (15, 85))
    return high - low >= 75


def repair_text_band(pixels, mask):
    """Interpolate along vertical edges and inpaint where the surfaces change."""
    fallback = cv2.inpaint(pixels, mask, 3, cv2.INPAINT_TELEA)
    covered = mask != 0
    rows = np.arange(mask.shape[0])[:, None]
    above = np.maximum.accumulate(np.where(covered, -1, rows), axis=0)
    below = np.minimum.accumulate(np.where(covered, len(rows), rows)[::-1], axis=0)[::-1]
    ys, xs = np.where(covered & (above >= 0) & (below < len(rows)))
    top, bottom = above[ys, xs], below[ys, xs]
    upper = pixels[top, xs].astype(np.float32)
    lower = pixels[bottom, xs].astype(np.float32)
    fraction = ((ys - top) / (bottom - top))[:, None]
    vertical = upper + fraction * (lower - upper)
    change = np.max(np.abs(upper - lower), axis=1)
    weight = np.clip((86 - change) / 55, 0, 1)[:, None]
    fallback[ys, xs] = np.rint(vertical * weight + fallback[ys, xs] * (1 - weight))
    pixels[covered] = fallback[covered]


def recover_footer_silhouette(original, result, bounds):
    """Recover dark extensions visible through a pale strip on a white surface."""
    left, top, right, bottom = bounds
    h = bottom - top
    if h < 16 or bottom + 3 > len(original) or top < 3:
        return
    src = original[top:bottom, left:right]
    dst = result[top:bottom, left:right]
    if left == 0:
        src, dst = src[:, ::-1], dst[:, ::-1]
    # Exclude the separate colored logo tile.
    src, dst = src[:, h:], dst[:, h:]
    if src.shape[1] < h or np.median(src[-3:]) < 235:
        return
    pixels = src.astype(np.float32)
    gray = gray_values(pixels)
    steps = np.diff(gray[:h//3], axis=0)
    support = (steps > 40) & (gray[:len(steps)] < 140)
    seam = int(np.argmax(support.sum(axis=1)))
    anchors = support[seam]
    if anchors.sum() < max(4, h//5):
        return
    # Infer the transmission from the same surface on both sides of the seam.
    band = pixels[seam+1:]
    white = np.percentile(band[:3], 90, axis=(0, 1))
    if white.min() < 225:
        return
    outside = np.median(pixels[:seam+1, anchors], axis=(0, 1))
    inside = np.median(band[:3, anchors], axis=(0, 1))
    gain = np.median((white - inside) / np.maximum(255 - outside, 1))
    if not .25 < gain < .85:
        return
    # Blue URL strokes are more saturated than the underlying neutral surface.
    solid = (gray_values(band) < 205) & (np.ptp(band, axis=2) < 21)
    _, labels = cv2.connectedComponents(solid.astype(np.uint8))
    seeds = np.unique(labels[0, anchors])
    connected = np.isin(labels, seeds[seeds != 0])
    target = dst[seam+1:]
    lost = connected & (target.min(axis=2) > 205)
    if lost.sum() >= max(4, h//5):
        # Restore the complete connected extension, including the blurred base.
        missing = np.isin(labels, np.unique(labels[lost]))
        recovered = 255 + (band[missing] - white) / gain
        target[missing] = np.clip(np.rint(recovered), 0, 255).astype(np.uint8)


def matching_footer_logos(image, bounds):
    """Match the footer's own emblem to separate prints on the product."""
    left, top, right, bottom = bounds
    size = bottom - top
    if size < 24 or right - left < 2 * size:
        return None
    blue = image[:, :, 0].astype(np.float32) - image[:, :, 2]
    start = left if left else right - size
    pad = max(1, size // 14)
    tile = blue[top+pad:bottom-pad, start+pad:start+size-pad]
    if tile.std() < 6:
        return None
    reference = cv2.resize(tile, (32, 32), interpolation=cv2.INTER_AREA)
    hue, sat, _ = cv2.split(cv2.cvtColor(image[:top], cv2.COLOR_BGR2HSV))
    ink = ((hue > 95) & (hue < 135) & (sat > 80)).astype(np.uint8)
    mask = np.zeros(image.shape[:2], np.uint8)
    for x, y, w, h, n in cv2.connectedComponentsWithStats(ink)[2][1:]:
        if not (max(16, size*.22) <= w <= size*2 and .78 < w/h < 1.24):
            continue
        if not .35 < n/(w*h) < .95:
            continue
        sample = cv2.resize(blue[y:y+h, x:x+w], (32, 32), interpolation=cv2.INTER_AREA)
        if sample.std() < 10 or cv2.matchTemplate(
                sample, reference, cv2.TM_CCOEFF_NORMED)[0, 0] < .73:
            continue
        margin = max(2, round(w*.06))
        mask[max(0,y-margin):y+h+margin, max(0,x-2*margin):x+w+margin] = 255
    return mask if mask.any() else None


def preserve_strip_details(original, result, bounds):
    """Recover a dark foot and its narrow stem lost against a white backdrop."""
    left, top, right, bottom = bounds
    src = original[top:bottom, left:right]
    dst = result[top:bottom, left:right]
    if left == 0:
        src, dst = src[:, ::-1], dst[:, ::-1]
    h, w = src.shape[:2]
    if h < 24 or w < 3*h:
        return
    # A small remnant of the blue tile can survive the surface guide.
    tile = dst[:, :h]
    blue = tile[:, :, 0].astype(int) - tile[:, :, 2]
    residue = (blue > 18).astype(np.uint8)
    if 0 < residue.mean() < .15 and np.median(np.abs(blue)) < 6:
        fringe = cv2.dilate(residue, np.ones((5, 19), np.uint8))
        residue |= fringe & (np.ptp(tile, axis=2) > 8)
        mask = cv2.dilate(residue, np.ones((5, 5), np.uint8))
        tile[:] = cv2.inpaint(tile, mask, 4, cv2.INPAINT_NS)

    gray = src[:, :, 1]
    _, labels, stats, _ = cv2.connectedComponentsWithStats((gray < 135).astype('uint8'))
    for i, (x, y, width, height, area) in enumerate(stats[1:], 1):
        if not (h < x < w-width and .2*h < width < h and .2*h < height < h
                and y > h*.35 and area > width*height*.5):
            continue
        footprint = labels == i
        if np.median(dst[footprint]) < 240:
            continue
        # Require a continuous dark vertical ridge rising from the middle
        # of the foot to a surviving edge, with white space on both sides.
        center = x + width//2
        start = y
        while start and dst[start-1, center].min() > 230:
            start -= 1
        if start == 0 or y-start < h*.12:
            continue
        shaft = gray[start:y, x:x+width]
        profile = np.median(shaft, axis=0)
        stem = np.flatnonzero(profile < 205)
        stem = stem[np.abs(stem-width//2) < width*.2]
        if len(stem) < 2 or np.ptp(stem) > width*.3:
            continue
        if np.mean(shaft[:, stem] < 215) < .8:
            continue
        if min(np.max(profile[:width//2]), np.max(profile[width//2:])) < 230:
            continue
        footprint[start:y+height//3, x+stem[0]:x+stem[-1]+1] = True
        # Use luminance to avoid copying the blue URL over the neutral support.
        dst[footprint] = gray[footprint, None]


def retain_print_under_tile(original, result, bounds):
    """Transfer surviving fine print on a saturated, flat package panel."""
    left, top, right, bottom = bounds
    h = bottom - top
    if left == 0 or top < 4 or bottom+4 > len(original) or h < 30:
        return
    src = original[top:bottom, left:left+h]
    dst = result[top:bottom, left:left+h]
    if src.shape[1] != h:
        return
    surround = original[bottom:bottom+4, left:left+h]
    color = np.median(surround, axis=(0, 1))
    if np.ptp(color) < 95 or np.median(np.abs(surround-color)) > 10:
        return
    # Printed dark strokes remain darker than the tinted tile. Ignore its
    # long frame and broad logo curves when transferring local contrast.
    gray = cv2.cvtColor(src, cv2.COLOR_BGR2GRAY)
    k = max(3, h//14) | 1
    contrast = cv2.morphologyEx(gray, cv2.MORPH_BLACKHAT, np.ones((k,k), np.uint8))
    ink = (contrast > 12) & (gray < 115)
    _, labels, stats, _ = cv2.connectedComponentsWithStats(ink.astype(np.uint8))
    valid = [i for i, (_, _, w, height, area) in enumerate(stats[1:], 1)
             if 2 <= height < h*.18 and w < h*.85 and area >= 4]
    if len(valid) < 8:
        return
    strength = np.clip(contrast.astype(float)/92, 0, .92)
    rows = np.count_nonzero(ink, axis=1) >= h*.12
    strength *= rows[:, None] & (gray < 130)
    dst[:] = np.rint(color * (1-strength[..., None])).astype(np.uint8)

    # Blend the strip on low-contrast background only, stopping at panel edges.
    block = result[top:bottom, left+h:right]
    above = original[top-4:top, left+h:right].astype(float)
    below = original[bottom:bottom+4, left+h:right].astype(float)
    samples = np.vstack((above, below))
    flat = np.ptp(samples, axis=0).max(axis=1) < 34
    flat &= samples.min(axis=(0, 2)) > 105
    ramp = np.linspace(0, 1, h)[:, None, None]
    surface = above.mean(axis=0)*(1-ramp) + below.mean(axis=0)*ramp
    block[:, flat] = np.rint(surface[:, flat]).astype(np.uint8)


def smooth_upper_caption(original, result, bounds):
    """Interpolate only uniform columns crossing a confirmed upper caption."""
    left, top, right, bottom = bounds
    h = bottom-top
    if bottom > len(original)*.5 or top < 3 or h < 15:
        return
    # Skip the emblem, which can straddle a device corner.
    if left == 0:
        right -= h
    else:
        left += h
    if right <= left:
        return
    upper = original[top-3:top, left:right].astype(np.float32)
    lower = original[bottom:bottom+3, left:right].astype(np.float32)
    samples = np.vstack((upper, lower))
    uniform = np.ptp(samples, axis=0).max(axis=1) < 32
    ref = samples.mean(axis=0)
    uniform &= np.ptp(ref, axis=1) < 16
    uniform &= (ref.max(axis=1) < 100) | (ref.min(axis=1) > 240)
    # Require the same flat fill on both inside edges of the overlay.
    band = original[top:bottom, left:right].astype(np.float32)
    inside = band[[h//5, -h//5]]
    uniform &= np.abs(inside[0]-inside[1]).max(axis=1) < 15
    uniform &= np.std(band, axis=0).max(axis=1) < 42
    flat = cv2.morphologyEx(uniform[None].astype(np.uint8), cv2.MORPH_OPEN,
                            np.ones((1, max(3, h//5)|1), np.uint8))[0] != 0
    ramp = np.linspace(0, 1, h)[:, None, None]
    patch = upper.mean(axis=0)*(1-ramp) + lower.mean(axis=0)*ramp
    result[top:bottom, left:right][:, flat] = np.rint(patch[:, flat]).astype(np.uint8)


def slanted_edges_cross_tile(image, bounds):
    """Detect parallel diagonal device edges that vertical fill would smear."""
    left, top, right, bottom = bounds
    size = bottom - top
    if left == 0:
        image = image[:, ::-1]
        left = image.shape[1] - right
    if size < 24 or left < size or top < size//2:
        return False
    patch = image[top-size//2:bottom, left-size:left+size]
    gray = cv2.cvtColor(patch, cv2.COLOR_BGR2GRAY)
    lines = cv2.HoughLinesP(cv2.Canny(gray, 50, 130), 1, np.pi/180,
                            threshold=size//3, minLineLength=size*.8,
                            maxLineGap=size*.14)
    if lines is None:
        return False
    crossings = []
    for x, y, end_x, end_y in lines[:, 0]:
        if x >= size*.6 or end_x <= size*1.25:
            continue
        slope = (end_y-y)/(end_x-x)
        level = (y + slope*(size-x))/size - .5
        if .12 < abs(slope) < .85 and .10 < level < .90:
            for angle, other in crossings:
                if abs(slope-angle) < .09 and abs(level-other) > .12:
                    return True
            crossings.append((slope, level))
    return False


def small_margin_strokes(image):
    """Find compressed blue text where JPEG merges the dots into letters."""
    height, width = image.shape[:2]
    if width > 650:
        return None
    start = int(height * .66)
    band = image[start:]
    tint = cv2.subtract(band[:, :, 0], band[:, :, 2])
    ink = (tint > 18).astype(np.uint8)
    joined = cv2.morphologyEx(ink, cv2.MORPH_CLOSE, np.ones((1, 9), np.uint8))
    gray = cv2.cvtColor(band, cv2.COLOR_BGR2GRAY)
    for x, y, w, h, _ in cv2.connectedComponentsWithStats(joined)[2][1:]:
        if not (5 <= h <= max(14, width * .06) and 7*h <= w <= 21*h and w > width*.18
                and (x < .07*width or x+w > .93*width) and y+h+3 < len(gray)):
            continue
        region = np.s_[y:y+h, x:x+w]
        below = gray[y+h+1:y+h+4, x:x+w]
        background = np.median(below)
        line = gray[region]
        dark = background < 35
        if dark:
            # Require a flat margin and a clear gap above the text so that
            # blue markings on the instrument are not included in the repair.
            if (y < 1 or np.percentile(below, 95) > background + 12
                    or np.percentile(gray[y, x:x+w], 90) > background + 18
                    or line.max() > background + 110):
                continue
            strokes = (line > background + 24) & (tint[region] > 10)
        elif background >= 235:
            strokes = (line < 220) & (line > 115) & (tint[region] > 10)
        else:
            # Compare against each column of the surrounding surface. Only
            # interpolate when both sides agree and the text has many strokes.
            if y < 3:
                continue
            above = gray[y-3:y, x:x+w]
            top = np.median(above, axis=0)
            bottom = np.median(below, axis=0)
            if (np.percentile(np.abs(top-bottom), 95) > 18
                    or np.std(top) > 16 or np.std(bottom) > 16):
                continue
            contrast = np.abs(line - np.linspace(top, bottom, h))
            bias = np.median(tint[y-3:y, x:x+w], axis=0)
            strokes = (contrast > 16) & (tint[region] > bias + 9)
            transitions = np.sum(np.diff(strokes.astype(int), axis=1) > 0, axis=1)
            if (np.percentile(contrast, 99) > 100
                    or np.count_nonzero(transitions >= 9) < max(2, h//4)
                    or strokes.any(axis=0).mean() < .35):
                continue
            result = np.zeros((height, width), np.uint8)
            result[start+y:start+y+h, x:x+w] = 255
            return result
        if np.max(np.sum(np.diff(strokes.astype(int), axis=1) > 0, axis=1)) < 9:
            continue
        mask = np.zeros_like(gray)
        mask[region] = strokes
        mask = cv2.dilate(mask, np.ones((3, 3), np.uint8))
        if dark:
            mask[region] |= (tint[region] > 10).astype(np.uint8)
            mask[:y] = 0
        else:
            mask[gray < 115] = 0
        result = np.zeros((height, width), np.uint8)
        result[start:] = mask * 255
        return result
    return None


def compressed_url_mask(image):
    """Recover small www addresses when JPEG chroma merges adjacent glyphs."""
    height, width = image.shape[:2]
    if min(height, width) > 800:
        return None
    blue, green, red = cv2.split(image.astype(np.int16))
    ink = (blue - np.maximum(green, red) > 28).astype(np.uint8)
    join = max(5, width // 32) | 1
    groups = cv2.morphologyEx(ink, cv2.MORPH_CLOSE, np.ones((3, join), np.uint8))
    mask = np.zeros_like(ink)
    for x, y, w, h, area in cv2.connectedComponentsWithStats(groups)[2][1:]:
        if not (5 <= h <= 20 and 7*h <= w <= 19*h and w >= width*.15
                and area > w*h*.45):
            continue
        roi = np.s_[y:y+h, x:x+w]
        gray = cv2.cvtColor(image[roi], cv2.COLOR_BGR2GRAY)
        strokes = cv2.morphologyEx(gray, cv2.MORPH_BLACKHAT, np.ones((5, 5), np.uint8))
        # At thumbnail scale a JPEG halo can join a dot to its neighbour.
        tiny = h <= 6
        letters = (strokes > (40 if tiny else 30)).astype(np.uint8)
        stats = cv2.connectedComponentsWithStats(letters)[2][1:]
        if sum(ch >= h*.5 for _, _, _, ch, _ in stats) < 7:
            continue
        dots = [cx for cx, cy, cw, ch, _ in stats
                if cy+ch >= h*.8 and max(cw, ch) <= max(2, h*.35)]
        if not any(.58*w < d < .85*w for d in dots):
            continue
        # A baseline dot following three repeating glyphs distinguishes
        # a web address from a blue instrument panel or model number.
        for d in dots:
            if not .15*w < d < .4*w:
                continue
            pitch = round(d / 3)
            prefix = strokes[:, :2*pitch]
            shifted = strokes[:, pitch:3*pitch]
            if prefix.std() < 10 or shifted.std() < 10:
                continue
            if cv2.matchTemplate(prefix, shifted, cv2.TM_CCOEFF_NORMED)[0, 0] > (.6 if tiny else .45):
                mask[roi] = ink[roi]
                break
    if mask.any():
        # JPEG ringing extends above and below the compressed blue band.
        return cv2.dilate(mask, np.ones((11, 7), np.uint8)) * 255
    return None


def outlined_domain_mask(image, detections):
    """Confirm wide YOLO boxes with white outlines and aligned domain dots."""
    if detections is None:
        return None
    height, width = image.shape[:2]
    result = np.zeros((height, width), np.uint8)
    for x, y, w, h, _ in cv2.connectedComponentsWithStats(detections)[2][1:]:
        if not (.45*width < w and .04*height < h < .24*height and w > 4*h):
            continue
        patch = image[y:y+h, x:x+w]
        bright = (patch.min(axis=2) > 185).astype(np.uint8)
        _, ids, stats, _ = cv2.connectedComponentsWithStats(bright)
        dots = [(a, b+d) for a, b, c, d, n in stats[1:]
                if .08*h < min(c,d) <= max(c,d) < .2*h
                and .35*c*d < n < .85*c*d and .45*h < b+d < .85*h]
        if not any(.22*w < j-i < .75*w and abs(u-v) < .06*h
                   for i,u in dots for j,v in dots):
            continue
        radius = max(2, round(h*.105))
        kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (2*radius+1,)*2)
        outlines = bright.copy()
        for index, (a,b,c,d,n) in enumerate(stats[1:], 1):
            if b == 0 or b+d == h or n < radius:
                outlines[ids == index] = 0
        if outlines.sum() < .04*w*h:
            continue
        baseline = int(np.median([v for _, v in dots]))
        # Outline strokes can be connected to the white backdrop at either end.
        edges = bright & cv2.dilate((patch.max(axis=2) < 165).astype(np.uint8), kernel)
        edges[:max(0, baseline-round(.55*h))] = 0
        edges[baseline+1:] = 0
        mask = cv2.dilate(outlines | edges, kernel)
        mask[cv2.cvtColor(patch, cv2.COLOR_BGR2HSV)[:,:,1] > 145] = 0
        result[y:y+h, x:x+w] = mask * 255
    return result if result.any() else None
