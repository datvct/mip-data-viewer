"""Segment an item from its background and export a PNG."""

from functools import lru_cache
import logging
from time import monotonic

import cv2
import numpy as np


logger = logging.getLogger(__name__)


class BackgroundEngineError(RuntimeError):
    """Report failures specific to an optional background engine."""


@lru_cache(maxsize=1)
def withoutbg_model():
    try:
        from withoutbg import WithoutBG
    except ImportError as error:
        raise BackgroundEngineError(
            "Chưa cài withoutBG trong môi trường Python của dịch vụ xử lý ảnh."
        ) from error
    logger.info("withoutBG: starting model load (downloads weights if not cached)")
    started = monotonic()
    try:
        model = WithoutBG.open_weights(providers=["CPUExecutionProvider"])
        model.preload()
    except Exception as error:
        logger.error("withoutBG: model load failed after %.1fs (%s)",
                     monotonic() - started, type(error).__name__)
        raise BackgroundEngineError(
            "Không nạp được model withoutBG. Kiểm tra mạng, bộ nhớ và log của dịch vụ withoutbg."
        ) from error
    logger.info("withoutBG: model ready in %.1fs", monotonic() - started)
    return model


def withoutbg_alpha(color):
    try:
        model = withoutbg_model()
        from PIL import Image

        source = Image.fromarray(cv2.cvtColor(color, cv2.COLOR_BGR2RGB))
        started = monotonic()
        logger.info("withoutBG: processing %dx%d image", source.width, source.height)
        cutout = model.remove_background(source)
        logger.info("withoutBG: image processed in %.1fs", monotonic() - started)
        opacity = np.asarray(cutout.getchannel("A"))
    except BackgroundEngineError:
        raise
    except Exception as error:
        raise BackgroundEngineError(
            "withoutBG đã nạp model nhưng không xử lý được ảnh. Kiểm tra log của dịch vụ withoutbg."
        ) from error
    if opacity.shape != color.shape[:2]:
        height, width = color.shape[:2]
        opacity = cv2.resize(opacity, (width, height), interpolation=cv2.INTER_LINEAR)
    return opacity


def change_background(image, background, engine="opencv", region=None):
    """Return a transparent or white-background copy at the original size."""
    if background not in ("transparent", "white"):
        raise ValueError("Chọn nền trắng hoặc nền trong suốt.")
    if engine not in ("opencv", "withoutbg"):
        raise ValueError("Công cụ tách nền không hợp lệ.")
    if region is not None and (
        not isinstance(region, list) or len(region) != 4
        or not all(type(value) in (int, float) and 0 <= value <= 1 for value in region)
        or not (region[0] < region[2] and region[1] < region[3])
    ):
        raise ValueError("Vùng tách nền không hợp lệ.")
    if image.ndim == 2:
        color = cv2.cvtColor(image, cv2.COLOR_GRAY2BGR)
    else:
        color = image[:, :, :3]
    if color.dtype == np.uint16:
        color = (color // 257).astype(np.uint8)
    if (image.ndim == 3 and image.shape[2] == 4
            and np.any(image[:, :, 3] < np.iinfo(image.dtype).max)):
        opacity = image[:, :, 3]
        if opacity.dtype == np.uint16:
            opacity = (opacity // 257).astype(np.uint8)
        if region is not None:
            left, top, right, bottom = region_pixels(region, color.shape[1], color.shape[0])
            clipped = np.zeros_like(opacity)
            clipped[top:bottom, left:right] = opacity[top:bottom, left:right]
            opacity = clipped
    elif engine == "withoutbg" and region is None:
        opacity = recover_package(color, withoutbg_alpha(color))
        opacity = recover_front_panel(color, opacity)
        opacity = recover_attached_cables(color, opacity)
        if not np.any(opacity > 127):
            raise ValueError("withoutBG chưa nhận diện được sản phẩm trong ảnh.")
    else:
        opacity = segment_item(color, region)

    if background == "transparent":
        return np.dstack((color, opacity))
    alpha = opacity.astype(np.float32)[:, :, None] / 255
    return np.rint(color * alpha + 255 * (1 - alpha)).astype(np.uint8)


def region_pixels(region, width, height):
    return tuple(round(value * size) for value, size in zip(region, (width, height) * 2))


def segment_item(color, region=None):
    height, width = color.shape[:2]
    if min(height, width) < 32:
        raise ValueError("Ảnh quá nhỏ để tách nền tự động.")
    scale = min(1, 960 / max(height, width))
    w, h = round(width * scale), round(height * scale)
    if min(w, h) < 8:
        raise ValueError("Ảnh quá hẹp để tách nền tự động.")
    working = cv2.resize(color, (w, h), interpolation=cv2.INTER_AREA)
    mask = background_seeds(working) if region is None else np.zeros((h, w), np.uint8)
    rect = None
    if region is not None:
        left, top, right, bottom = region_pixels(region, w, h)
        if min(right - left, bottom - top) < 8 or (left, top, right, bottom) == (0, 0, w, h):
            raise ValueError("Khoanh sát vật muốn giữ và chừa nền bên ngoài vùng chọn.")
        rect = (left, top, right - left, bottom - top)
    elif not np.any(mask == cv2.GC_PR_FGD):
        raise ValueError("Chưa thấy sản phẩm tách biệt với nền.")
    cv2.grabCut(
        working, mask, rect, np.zeros((1, 65)), np.zeros((1, 65)),
        3, cv2.GC_INIT_WITH_RECT if rect else cv2.GC_INIT_WITH_MASK,
    )
    foreground = ((mask == cv2.GC_FGD) | (mask == cv2.GC_PR_FGD)).astype(np.uint8)
    count = np.count_nonzero(foreground)
    minimum = 8 if rect else .005 * foreground.size
    if not minimum <= count <= .995 * foreground.size:
        raise ValueError("Chưa tách được sản phẩm khỏi nền. Hãy thử ảnh có viền nền rõ hơn.")
    # Preserve separate parts and fine cables. Ignore isolated one-pixel noise.
    _, labels, stats, _ = cv2.connectedComponentsWithStats(foreground)
    keep = stats[:, cv2.CC_STAT_AREA] >= 3
    keep[0] = False
    foreground = keep[labels]
    if rect is None:
        foreground = recover_pale_foreground(working, foreground)
        foreground = trim_round_cast_shadow(working, foreground)
    opacity = foreground.astype(np.uint8) * 255
    return cv2.resize(opacity, (width, height), interpolation=cv2.INTER_LINEAR)


def recover_pale_foreground(image, foreground):
    """Keep faint product surfaces that connect to a confident foreground."""
    border = np.concatenate((image[0], image[-1], image[:, 0], image[:, -1]))
    reference = np.median(border, axis=0)
    noise = np.percentile(np.max(np.abs(border - reference), axis=1), 95)
    if reference.min() < 210 or np.ptp(reference) > 10 or noise > 2:
        return foreground

    difference = np.max(np.abs(image - reference), axis=2)
    faint = (difference > noise + 1).astype(np.uint8)
    faint = cv2.morphologyEx(faint, cv2.MORPH_CLOSE, np.ones((3, 3), np.uint8))
    _, labels, stats, _ = cv2.connectedComponentsWithStats(faint, connectivity=4)
    overlap = np.bincount(labels[foreground], minlength=len(stats))
    area = stats[:, cv2.CC_STAT_AREA]
    keep = (overlap >= 12) & (overlap >= .25 * area)
    border_labels = np.concatenate((labels[0], labels[-1], labels[:, 0], labels[:, -1]))
    keep[border_labels] = False
    return foreground | keep[labels]


def trim_round_cast_shadow(image, foreground):
    """Separate a soft halo from the sharp rim of a pale, rounded object."""
    mask = foreground.astype(np.uint8)
    contours, _ = cv2.findContours(mask, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    gray = cv2.cvtColor(image, cv2.COLOR_BGR2GRAY)
    result = foreground.copy()
    angles = np.linspace(0, 2 * np.pi, 180, endpoint=False)
    directions = np.stack((np.cos(angles), np.sin(angles)), axis=1)
    for contour in contours:
        area = cv2.contourArea(contour)
        if area < .06 * mask.size:
            continue
        x, y, width, height = cv2.boundingRect(contour)
        if (min(x, y, mask.shape[1] - x - width, mask.shape[0] - y - height) < 3
                or not .72 <= width / height <= 1.4
                or area < .96 * cv2.contourArea(cv2.convexHull(contour))):
            continue
        component = np.zeros_like(mask)
        cv2.drawContours(component, [contour], -1, 1, cv2.FILLED)
        if np.median(gray[component != 0]) < 215:
            continue
        rim = shadow_rim(gray, component, contour, directions)
        if rim is None:
            continue
        inside = np.zeros_like(mask)
        cv2.fillPoly(inside, [rim], 1)
        result[(component != 0) & (inside == 0)] = False
    return result


def shadow_rim(gray, component, contour, directions):
    moments = cv2.moments(contour)
    center = np.array([moments["m10"], moments["m01"]]) / moments["m00"]
    radius = np.arange(1, np.linalg.norm(contour[:, 0] - center, axis=1).max() + 5)
    points = center + directions[:, None, :] * radius[None, :, None]
    x, y = np.rint(points).astype(np.int32).transpose(2, 0, 1)
    x = x.clip(0, gray.shape[1] - 1)
    y = y.clip(0, gray.shape[0] - 1)
    outer = np.max(np.where(component[y, x], radius, 0), axis=1)
    values = gray[y, x].astype(np.int16)
    rays = np.arange(len(outer))
    near, middle, far = (
        values[rays, np.rint(outer * fraction).astype(np.int32) - 1]
        for fraction in (.91, .95, .99)
    )
    soft = (middle - near >= 2) & (far - middle >= 1) & (far - near <= 22)
    if soft.mean() < .75:
        return None
    step = max(2, round(np.median(outer) * .009))
    slope = values[:, :-2 * step] - values[:, 2 * step:]
    sample = radius[step:-step]
    depth = outer[:, None] - sample
    candidates = (depth >= .06 * outer[:, None]) & (depth <= .23 * outer[:, None])
    # Prefer the outermost well-defined edge to interior seams and lettering.
    matches = candidates & (slope >= 7) & (values[:, :-2 * step] >= 222)
    rim = np.max(np.where(matches, sample, 0), axis=1)
    valid = np.flatnonzero(rim > 0)
    if len(valid) < .80 * len(rim):
        return None
    if np.max(np.diff(np.r_[valid, valid[0] + len(rim)])) > .12 * len(rim):
        return None
    rim = np.interp(np.arange(len(rim)), valid, rim[valid], period=len(rim))
    rim = np.median(np.stack([np.roll(rim, offset) for offset in range(-2, 3)]), axis=0)
    return np.rint(center + directions * (rim[:, None] + 1)).astype(np.int32)


def background_seeds(image):
    height, width = image.shape[:2]
    band = max(2, min(height, width) // 50)
    mask = np.full((height, width), cv2.GC_PR_FGD, dtype=np.uint8)
    mask[:band] = mask[-band:] = cv2.GC_PR_BGD
    mask[:, :band] = mask[:, -band:] = cv2.GC_PR_BGD

    # When the corners agree, use matching background pixels connected to
    # the frame. Matching pixels enclosed by the item remain eligible foreground.
    corners = [image[rows, cols].reshape(-1, 3)
               for rows in (slice(0, band), slice(-band, None))
               for cols in (slice(0, band), slice(-band, None))]
    samples = np.concatenate(corners)
    reference = np.median(samples, axis=0)
    if np.percentile(np.max(np.abs(samples - reference), axis=1), 90) <= 22:
        neutral = (np.max(np.abs(image.astype(np.float32) - reference), axis=2) <= 14).astype(np.uint8)
        _, labels = cv2.connectedComponents(neutral, connectivity=4)
        touching = np.unique(np.concatenate((labels[0], labels[-1], labels[:, 0], labels[:, -1])))
        mask[np.isin(labels, touching[touching != 0])] = cv2.GC_BGD
    return mask


def package_side(lab, reference):
    """Fit a long edge from the corner background into a close-up package."""
    height, width = lab.shape[:2]
    strip = lab[:, :width // 4].astype(np.float32) - reference
    changed = (np.linalg.norm(strip[:, :, 1:], axis=2) > 11) | (abs(strip[:, :, 0]) > 48)
    depth = np.argmax(changed, axis=1)
    rows = np.flatnonzero((depth > 2) & (depth < width * .21))
    if rows.size < .4 * height:
        return None
    slope, start = np.polyfit(rows, depth[rows], 1)
    for _ in range(2):
        keep = abs(depth[rows] - (slope * rows + start)) < max(4, width * .012)
        rows = rows[keep]
        if rows.size < height * .36:
            return None
        slope, start = np.polyfit(rows, depth[rows], 1)
    if not (.04 * width < start < .22 * width and -.3 < slope < -.03):
        return None
    edge = start + slope * np.arange(height)
    if edge[-1] > .03 * width:
        return None
    return np.maximum(0, edge)


def recover_package(color, opacity):
    """Recover a cropped trapezoid when the model kept only its inner label."""
    height, width = opacity.shape
    if min(height, width) < 160 or not .12 < opacity.mean()/255 < .58:
        return opacity
    if (opacity[:height//5] > 127).mean() > .08:
        return opacity
    lab = cv2.cvtColor(cv2.GaussianBlur(color, (5, 5), 0), cv2.COLOR_BGR2LAB)
    sides = (lab, lab[:, ::-1])
    refs = [np.median(side[:height//20, :width//50], axis=(0, 1)) for side in sides]
    if np.linalg.norm(refs[0] - refs[1]) > 18:
        return opacity
    left, right = [package_side(side, ref) for side, ref in zip(sides, refs)]
    if left is None or right is None:
        return opacity
    # Confirm that the foreground extends through the lower frame edge.
    bottom = lab[-height//30:, width//5:-width//5].astype(float)
    if (np.linalg.norm(bottom - refs[0], axis=2) < 35).mean() > .15:
        return opacity
    x = np.arange(width)
    distance = np.minimum(x - left[:, None], width - 1 - x - right[:, None])
    # Check the first horizontal seam across the top, above the printed label.
    top = lab[:height//12, :, 0].astype(float)
    cols = np.arange(int(left[0])+5, width-int(right[0])-5)
    changes = abs(top[:, cols] - top[0, cols]) > 40
    first = np.argmax(changes, axis=0)
    if (first > 0).mean() < .8:
        return opacity
    slope, intercept = np.polyfit(cols, first, 1)
    if (abs(first - slope*cols - intercept) < max(3, height*.008)).mean() < .8:
        return opacity
    distance = np.minimum(distance, np.arange(height)[:, None] - slope*x - intercept)
    return np.clip((distance + 1) * 255, 0, 255).astype(np.uint8)


def recover_front_panel(color, opacity):
    """Bridge missing panel sections only above a visible shared bottom edge."""
    h, w = opacity.shape
    if min(h, w) < 160:
        return opacity
    solid = opacity > 200
    bottom = h - 1 - np.argmax(solid[::-1], axis=0)
    bottom[~solid.any(axis=0)] = 0
    radius = max(2, round(h * .004))
    counts = np.bincount(bottom, minlength=h)
    support = np.convolve(counts, np.ones(2 * radius + 1), mode="same")
    support[:int(h * .55)] = 0
    support[-2 * radius:] = 0
    base = int(support.argmax())
    if support[base] < .24 * w:
        return opacity

    # Require an intact roof and solid side supports around the gap.
    start = max(0, base - round(h * .25))
    band = solid[start:base-radius]
    supports = np.flatnonzero(band.mean(axis=0) > .85)
    if not supports.size or np.ptp(supports) < .38 * w:
        return opacity
    left, right = supports[0], supports[-1] + 1
    roofs = np.flatnonzero(band[:, left:right].mean(axis=1) > .96)
    if not roofs.size:
        return opacity
    top = start + roofs[-1]
    if base - top < .04 * h:
        return opacity

    # A real gap between legs lacks the continuous shadow of a bottom lip.
    gray = cv2.cvtColor(color, cv2.COLOR_BGR2GRAY).astype(np.int16)
    offsets = np.arange(base-radius, base+radius+1)
    drop = gray[offsets-radius] - gray[offsets+radius]
    if (drop.max(axis=0)[left:right] > 25).mean() < .45:
        return opacity
    result = opacity.copy()
    partial = solid[top:base-radius].mean(axis=0) < .93
    partial[:left] = partial[right:] = False
    _, _, stats, _ = cv2.connectedComponentsWithStats(
        partial[None].astype(np.uint8))
    for x, _, width, _, _ in stats[1:]:
        if not .04*w <= width <= .32*w:
            continue
        cols = slice(x, x+width)
        scores = (drop[:, cols] > 25).mean(axis=1)
        if scores.max() < .72:
            continue
        edge = int(np.median(offsets[scores >= .9 * scores.max()]))
        pad = max(2, round(.018 * w))
        span = slice(max(left, x-pad), min(right, x+width+pad))
        full = np.flatnonzero(solid[start:top+1, span].all(axis=1))
        ceiling = start + full[-1] if full.size else top
        result[ceiling:edge, span] = 255
    return result


def recover_attached_cables(color, opacity):
    """Keep colored wires exiting a notch in an otherwise level machine base."""
    height, width = opacity.shape
    solid = opacity > 127
    base = height - 1 - np.argmax(solid[::-1], axis=0)
    base[~solid.any(axis=0)] = 0
    if np.max(base) < .75 * height:
        return opacity
    sat = cv2.cvtColor(color, cv2.COLOR_BGR2HSV)[:, :, 1]
    limit = int(height * .7)
    strands = (sat[limit:] > 100) & ~solid[limit:]
    count, labels, stats, _ = cv2.connectedComponentsWithStats(strands.astype(np.uint8))
    result = opacity.copy()
    pad = max(3, width // 55)
    for i, (x, y, w, h, n) in enumerate(stats[1:], 1):
        if not (.04*width < w < .28*width and .035*height < h < .2*height):
            continue
        if x < pad or x+w+pad >= width or n > .65*w*h:
            continue
        part = labels[y:y+h, x:x+w] == i
        ys, xs = np.nonzero(part)
        contact = abs(ys + limit + y - base[xs+x]) < max(3, height//140)
        touching = np.unique(xs[contact]) + x
        if touching.size < .3*w:
            continue
        first, last = touching[0], touching[-1]
        sides = [np.max(base[first-pad:first]), np.max(base[last:last+pad])]
        if abs(sides[0]-sides[1]) > .025*height:
            continue
        line = int(min(sides))
        if not limit+y+.012*height < line < limit+y+h:
            continue
        # Fill only the indentation above the baseline, following wires below.
        cols = np.arange(first, last+1)
        cols = cols[base[cols] >= limit+y-pad]
        result[limit+y-pad:line, cols] = 255
        result[limit+y:limit+y+h, x:x+w][part] = 255
    return result
