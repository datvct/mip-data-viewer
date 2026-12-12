"""Local HTTP service for removing a matching watermark from an image."""

import base64
import json
import logging
import os
from contextvars import ContextVar
from functools import lru_cache
from urllib.request import Request, urlopen
from http.server import BaseHTTPRequestHandler, HTTPServer

os.environ.setdefault("OPENCV_IO_MAX_IMAGE_PIXELS", "12000000")

import watermark_models
import cv2
import numpy as np

from background import BackgroundEngineError, change_background
from image_review import check_faint_text, compare_images, repair_footer_domains, repair_tinted_domains
from contact_overlay import (
    matching_footer_logos, retain_print_under_tile, recover_footer_silhouette, preserve_strip_details,
    compressed_url_mask, outlined_domain_mask, small_margin_strokes, blue_corner_url_mask, footer_banner_mask, footer_text_residue, footer_tile_residue, guide_flat_footer_surface,
    has_aligned_glyphs, inset_contact_strip_mask, repair_translucent_footer, restore_translucent_strip, stripe_has_text,
    translucent_footer_banner, smooth_upper_caption, slanted_edges_cross_tile,
)
from repeated_watermark import has_stamp_residue, remove_repeated_watermark, repeat_review_mask, stamp_blue_trace
from text_watermark import pale_overlay_mask, retry_tiled_light_residue, text_watermark_mask, tiled_light_pattern, undo_light_overlay

cv2.setNumThreads(1)
MAX_REQUEST_BYTES = 15 * 1024 * 1024
MIN_CONFIDENCE = 0.92
processing_engines = ContextVar("processing_engines", default=None)
unavailable_engines = ContextVar("unavailable_engines", default=None)


def decode(value, mode=cv2.IMREAD_COLOR):
    """Decode an image sent as base64."""
    data = base64.b64decode(value, validate=True)
    image = cv2.imdecode(np.frombuffer(data, dtype=np.uint8), mode)
    if image is None:
        raise ValueError("Không đọc được ảnh.")
    return image


@lru_cache(maxsize=1)
def lama_model():
    import torch
    from simple_lama_inpainting import SimpleLama

    torch.set_num_threads(2)
    return SimpleLama(device="cpu")


def restore(image, mask, engine, *, opencv_method=cv2.INPAINT_TELEA, timeout=120):
    if engine == "opencv":
        return cv2.inpaint(image, mask, 3, opencv_method)
    if engine == "lama":
        if (watermark_models.ROOT / "lama.onnx").is_file():
            return watermark_models.complete(image, mask)
        from PIL import Image

        rgb = Image.fromarray(cv2.cvtColor(image, cv2.COLOR_BGR2RGB))
        result = lama_model()(rgb, Image.fromarray(mask))
        height, width = image.shape[:2]
        pixels = np.asarray(result.convert("RGB"))[:height, :width]
        return cv2.cvtColor(pixels, cv2.COLOR_RGB2BGR)

    def png_base64(array):
        return base64.b64encode(cv2.imencode(".png", array)[1]).decode("ascii")

    url = os.environ.get("IOPAINT_URL", "http://127.0.0.1:8790").rstrip("/")
    data = json.dumps({"image": png_base64(image), "mask": png_base64(mask)}).encode()
    request = Request(url + "/api/v1/inpaint", data, {"Content-Type": "application/json"})
    with urlopen(request, timeout=timeout) as response:
        result = response.read(MAX_REQUEST_BYTES)
    return cv2.imdecode(np.frombuffer(result, dtype=np.uint8), cv2.IMREAD_COLOR)


def restore_masked(image, mask, engine, *, opencv_method=cv2.INPAINT_TELEA):
    if engine == "hybrid":
        restored = restore_with_lama(image, mask)
        if restored is not None:
            return restored
        engine = "opencv"
    restored = restore(image, mask, engine, opencv_method=opencv_method)
    if restored is None or restored.shape != image.shape:
        raise RuntimeError("Kích thước ảnh kết quả không hợp lệ.")
    restored[mask == 0] = image[mask == 0]
    record_engine(engine)
    return restored


def record_engine(engine):
    used = processing_engines.get()
    if used is not None:
        used.add(engine)


def restore_flat_edges(image, mask, engine):
    """Fill isolated marks from a uniform light margin before using inpainting."""
    result = image.copy()
    remaining = mask.copy()
    _, labels, stats, _ = cv2.connectedComponentsWithStats(mask)
    height, width = mask.shape
    padding = max(3, round(min(height, width) * .007))
    kernel = np.ones((2 * padding + 1,) * 2, np.uint8)
    for index, (x, y, w, h, _) in enumerate(stats[1:], 1):
        if (min(x, y, width - x - w, height - y - h) < padding
                or not (y + h <= .32 * height or y >= .76 * height)):
            continue
        area = np.s_[y - padding:y + h + padding, x - padding:x + w + padding]
        component = (labels[area] == index).astype(np.uint8)
        expanded = cv2.dilate(component, kernel) != 0
        ring = expanded & (mask[area] == 0)
        if y >= .84 * height and image[y, x:x + w].min() >= 225:
            # A footer can sit immediately below the device. Leave the upper strip intact.
            ring[:padding] = False
        if not ring.any():
            continue
        samples = image[area][ring]
        low, median, high = np.percentile(samples, (1, 50, 99), axis=0)
        if (samples.min() < 225 or low.min() < 242 or np.ptp(median) > 6
                or (high - low).max() > 12):
            continue
        result[area][expanded & ((component != 0) | ring)] = np.rint(median).astype(np.uint8)
        remaining[area][component != 0] = 0
        record_engine("opencv")
    return restore_masked(result, remaining, engine) if remaining.any() else result


def restore_with_lama(image, mask):
    """Apply a LaMa backend only to the masked pixels in a bounded crop."""
    x, y, width, height = cv2.boundingRect(mask)
    padding = max(64, min(160, max(width, height) // 2))
    window = np.s_[max(0, y - padding):y + height + padding,
                   max(0, x - padding):x + width + padding]
    crop, selected = image[window], mask[window]
    crop_height, crop_width = crop.shape[:2]
    scale = min(1, 1024 / max(crop_height, crop_width))
    size = (max(1, round(crop_width * scale)), max(1, round(crop_height * scale)))
    image_input = cv2.resize(crop, size, interpolation=cv2.INTER_AREA)
    mask_input = cv2.resize(selected.astype(np.float32), size, interpolation=cv2.INTER_AREA)
    mask_input = (mask_input != 0).astype(np.uint8) * 255
    unavailable = unavailable_engines.get()
    engines = processing_engines.get() or set()
    candidates = ("lama",) if "yolo" in engines else ("lama", "iopaint")
    for candidate in candidates:
        if unavailable is not None and candidate in unavailable:
            continue
        try:
            output = restore(image_input, mask_input, candidate, timeout=45)
            if output is None or output.shape != image_input.shape:
                raise RuntimeError("Invalid inpainting result")
            output = cv2.resize(output, (crop_width, crop_height), interpolation=cv2.INTER_CUBIC)
        except Exception as error:
            if unavailable is not None:
                unavailable.add(candidate)
            logging.warning("Image backend %s unavailable (%s)", candidate, type(error).__name__)
            continue
        restored = image.copy()
        restored[window][selected != 0] = output[selected != 0]
        record_engine(candidate)
        return restored
    return None


def template_mask(image, template):
    """Return a mask for a single unambiguous template match."""
    height, width = image.shape[:2]
    rows, columns = template.shape[:2]
    if rows < 8 or columns < 8 or rows * columns > min(150_000, width * height / 10):
        raise ValueError("Mẫu logo cần từ 8 × 8 px và tối đa 10% diện tích ảnh.")
    if rows > height or columns > width:
        return None
    channels = template.std(axis=(0, 1))
    if channels.max() < 8:
        raise ValueError("Mẫu logo có quá ít chi tiết để đối chiếu.")

    scores = cv2.matchTemplate(image, template, cv2.TM_CCOEFF_NORMED)
    _, confidence, _, (x, y) = cv2.minMaxLoc(scores)
    if confidence < MIN_CONFIDENCE:
        return None
    scores[max(0, y - rows // 2):y + rows // 2 + 1,
           max(0, x - columns // 2):x + columns // 2 + 1] = -1
    if scores.max() >= MIN_CONFIDENCE:
        return None

    mask = np.zeros((height, width), dtype=np.uint8)
    mask[max(0, y - 1):y + rows + 1, max(0, x - 1):x + columns + 1] = 255
    return mask


def edge_watermark_mask(image, *, require_margin=False):
    """Find small marks separated from the product by a light background."""
    height, width = image.shape[:2]
    hsv = cv2.cvtColor(image, cv2.COLOR_BGR2HSV)
    hue = hsv[:, :, 0]
    saturation = hsv[:, :, 1]
    brightness = hsv[:, :, 2]
    foreground = ((saturation >= 24) & (brightness >= 145)).astype(np.uint8)
    top = round(height * 0.37)
    foreground[:top] |= ((saturation[:top] >= 24) | (brightness[:top] < 205)).astype(np.uint8)
    near_white = (saturation <= 22) & (brightness >= 220)
    mask = np.zeros((height, width), dtype=np.uint8)
    colored_corner_mask(image, mask)
    contours = []
    for kernel_height in sorted({3, max(3, height // 100)}):
        kernel = cv2.getStructuringElement(
            cv2.MORPH_RECT, (max(3, width // 45), kernel_height)
        )
        groups = cv2.dilate(foreground, kernel)
        found, _ = cv2.findContours(groups, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
        contours.extend(found)
    anchors = []
    corner_badges = []
    for contour in contours:
        x, y, w, h = cv2.boundingRect(contour)
        corner = x >= width * 0.72 or x + w <= width * 0.36
        top_mark = y + h <= height * 0.24
        top_corner = corner and y <= height * 0.17 and y + h <= height * 0.32
        below_corner = corner and not top_mark and height * 0.17 < y and y + h <= height * 0.37
        bottom_mark = y >= height * 0.76 and w >= width * 0.12
        if not (top_corner or below_corner or top_mark or bottom_mark):
            continue
        if w < 7 or h < 4 or w * h > width * height * 0.055:
            continue
        if bottom_mark:
            patch = cv2.cvtColor(image[y:y + h, x:x + w], cv2.COLOR_BGR2GRAY)
            if not stripe_has_text(patch):
                continue
        pad = max(2, min(height, width) // 100)
        if require_margin and min(x, y, width - x - w, height - y - h) < pad:
            continue
        left, top = max(0, x - pad), max(0, y - pad)
        right, bottom = min(width, x + w + pad), min(height, y + h + pad)
        patch = near_white[top:bottom, left:right]
        ring = np.ones(patch.shape, dtype=bool)
        ring[y - top:y - top + h, x - left:x - left + w] = False
        if not ring.any() or patch[ring].mean() < 0.90:
            continue
        if patch.mean() < 0.45:
            continue
        if top_corner:
            anchors.append((x, y + h, w))
        if below_corner:
            corner_badges.append((x, y, w, h))
        else:
            mask[y:y + h, x:x + w] = 255
    # A second badge can sit just below the top band and share the same alignment.
    for x, y, w, h in corner_badges:
        if any(
            0 <= y - bottom <= height * 0.055
            and min(x + w, left + anchor_width) - max(x, left) >= 0.68 * max(w, anchor_width)
            for left, bottom, anchor_width in anchors
        ):
            margin = max(1, round(min(mask.shape) / 240))
            mask[y - margin:y + h + margin, max(0, x - margin):x + w + margin] = 255
    pale = (
        (hue >= 82) & (hue <= 125) & (saturation >= 5)
        & (saturation <= 38) & (brightness >= 234)
    )
    # The solid core of pale blue footer lettering can have higher saturation
    # than its antialiased edges. Include both before testing the white border.
    footer_rows = np.s_[round(height * .84):]
    pale[footer_rows] |= (
        (hue[footer_rows] >= 82) & (hue[footer_rows] <= 125)
        & (saturation[footer_rows] >= 5) & (saturation[footer_rows] <= 85)
        & (brightness[footer_rows] >= 225)
    )
    add_pale_border_mask(mask, pale, near_white, saturation, require_margin=require_margin)
    corner_url = blue_corner_url_mask(image)
    if corner_url is not None:
        mask |= corner_url
    inset_strip = inset_contact_strip_mask(image)
    if inset_strip is not None:
        mask |= inset_strip
    return mask if mask.any() else None


def colored_corner_mask(image, mask):
    """Find an isolated corner mark on a smooth, colored background."""
    height, width = mask.shape
    if min(height, width) < 90:
        return
    top = round(height * .28)
    pixels = image[:top].astype(np.float32)
    tone = np.median(pixels, axis=1, keepdims=True)
    difference = np.max(np.abs(pixels - tone), axis=2)
    upper = slice(0, round(height * .12))
    if np.median(np.ptp(tone[upper], axis=2)) < 35 or np.mean(difference[upper] < 16) < .75:
        return
    groups = cv2.dilate((difference >= 32).astype(np.uint8),
                        np.ones((3, max(3, width // 42)), dtype=np.uint8))
    contours, _ = cv2.findContours(groups, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    margin = max(3, round(min(height, width) * .012))
    for contour in contours:
        x, y, w, h = cv2.boundingRect(contour)
        if not (
            (x + w <= width * .36 or x >= width * .64) and y + h <= height * .23
            and .07 * width <= w <= .34 * width and .035 * height <= h <= .15 * height
            and x >= margin and y >= margin and x + w + margin <= width
            and 1.35 <= w / h <= 6
        ):
            continue
        patch = difference[y - margin:y + h + margin, x - margin:x + w + margin]
        ring = np.ones(patch.shape, dtype=bool)
        ring[margin:margin + h, margin:margin + w] = False
        if ring.any() and np.mean(patch[ring] < 18) >= .96:
            mask[y - margin:y + h + margin, x - margin:x + w + margin] = 255


def attached_badge_boxes(ink, light, padding):
    """Trace frame sides even when the badge and product form one contour."""
    height, width = ink.shape
    size = max(3, round(width * .065))
    lines = cv2.morphologyEx(ink, cv2.MORPH_OPEN, np.ones((1, size), np.uint8))
    contours, _ = cv2.findContours(lines, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    for contour in contours:
        x, y, w, thickness = cv2.boundingRect(contour)
        if thickness > max(3, .04 * w) or not .07 * width <= w <= .28 * width:
            continue
        reach = max(2, w // 20)
        left = max(0, x - reach)
        right = min(width, x + w + reach)
        # A real top rail has empty space immediately above it.
        if y < padding or light[y - padding:y, x:x + w].mean() < .9:
            continue
        end = min(height, y + round(.92 * (right - left)) + 1)
        sides = np.column_stack((
            ink[y:end, left:x + reach].any(axis=1),
            ink[y:end, x + w - reach:right].any(axis=1),
        ))
        breaks = np.flatnonzero(~sides[thickness:].all(axis=1))
        if not breaks.size:
            continue
        h = thickness + int(breaks[0])
        if h < .37 * w:
            continue
        left_ink = ink[y:y + h, left:x + reach].mean(axis=0)
        right_ink = ink[y:y + h, x + w - reach:right].mean(axis=0)
        left_edge = np.flatnonzero(left_ink >= .88)
        right_edge = np.flatnonzero(right_ink >= .88)
        if not left_edge.size or not right_edge.size:
            continue
        left = left + int(left_edge[0])
        right = x + w - reach + int(right_edge[-1]) + 1
        yield left, y, right - left, h


def framed_corner_badges(image, *, adjacent):
    """Find framed labels and the nearby background around them."""
    height, width = image.shape[:2]
    top = round(height * 0.42)
    if min(top, width) < 16:
        return
    _, saturation, brightness = cv2.split(cv2.cvtColor(image[:top], cv2.COLOR_BGR2HSV))
    ink = saturation >= 38 if adjacent else (saturation >= 14) | (brightness < 215)
    light_background = (saturation <= 22) & (brightness >= 220)
    unit = min(height, width)
    gap = max(1, round(unit / 300))
    # Horizontal closing keeps a nearby logo above the badge from joining it.
    kernel = np.ones((1 if adjacent else 2 * gap + 1, 2 * gap + 1), dtype=np.uint8)
    closed = cv2.morphologyEx(ink.astype(np.uint8), cv2.MORPH_CLOSE, kernel)
    contours, _ = cv2.findContours(closed, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    padding = max(2, round(unit * 0.01))
    boxes = [cv2.boundingRect(contour) for contour in contours]
    if adjacent:
        boxes.extend(attached_badge_boxes(closed, light_background, padding))
    accepted = []
    for x, y, w, h in boxes:
        if not (
            0.07 * width <= w <= 0.28 * width and 0.04 * height <= h <= 0.18 * height
            and 0.37 <= h / w <= 0.92 and abs((x + w / 2) / width - 0.5) >= 0.23
            and x >= padding and y >= padding and x + w + padding <= width
            and y + h + padding <= top
        ):
            continue
        # The colored brand band can sit above or below the light caption.
        mark = ink[y:y + h, x:x + w]
        rows, columns = max(2, h // 6), max(2, w // 6)
        top_edge = mark[:rows].mean(axis=1).max()
        bottom_edge = mark[-rows:].mean(axis=1).max()
        left_edge = mark[:, :columns].mean(axis=0).max()
        right_edge = mark[:, -columns:].mean(axis=0).max()
        upper, lower = np.array_split(mark[rows:-rows, columns:-columns], 2)
        edge_coverage = 0.88 if adjacent else 0.72
        if min(top_edge, bottom_edge, left_edge, right_edge) < edge_coverage:
            continue
        if not upper.size or not lower.size:
            continue
        caption, band = sorted((upper, lower), key=np.mean)
        # A short solid stripe with white lettering can occupy only part of its half.
        solid_rows = np.count_nonzero(band.mean(axis=1) >= .80)
        if caption.mean() > .57 or (
            band.mean() < .59 and not (caption.mean() <= .38 and solid_rows >= max(2, len(band) // 3))
        ):
            continue
        if any(abs(x - a) <= padding and abs(y - b) <= padding
               and abs(w - c) <= padding and abs(h - d) <= padding
               for a, b, c, d in accepted):
            continue
        accepted.append((x, y, w, h))
        yield x, y, w, h, padding, light_background


def badges_with_neutral_lower_frame(image):
    """Find a colored header joined to a light caption by a neutral frame."""
    height, width = image.shape[:2]
    top = round(height * .38)
    padding = max(2, round(min(height, width) * .01))
    _, saturation, _ = cv2.split(cv2.cvtColor(image[:top], cv2.COLOR_BGR2HSV))
    colored = saturation >= 38
    dark = image[:top].min(axis=2) < 225
    closed = cv2.morphologyEx(colored.astype(np.uint8), cv2.MORPH_CLOSE, np.ones((1, 5), np.uint8))
    contours, _ = cv2.findContours(closed, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    for contour in contours:
        x, y, w, h = cv2.boundingRect(contour)
        right, header_end = x + w, y + h
        if not (.07 * width <= w <= .24 * width and .22 <= h / w <= .48
                and abs((x + w / 2) / width - .5) >= .23
                and x >= padding and y >= padding and right + padding <= width
                and colored[y:header_end, x:right].mean() >= .67):
            continue
        caption = dark[header_end:min(top, header_end + h), x:right]
        floor = np.flatnonzero(caption.mean(axis=1) >= .86)
        floor = floor[floor >= max(3, h // 3)]
        if not floor.size:
            continue
        frame = caption[:floor[0]]
        side = max(2, w // 24)
        if (frame[:, side:-side].mean() > .36
                or min(frame[:, :side].any(axis=1).mean(), frame[:, -side:].any(axis=1).mean()) < .87):
            continue
        bottom = header_end + int(floor[0]) + 1
        if max(dark[y:bottom, x - padding:x - padding // 2].mean(),
               dark[y:bottom, right + padding // 2:right + padding].mean()) > .09:
            continue
        halo = max(1, padding // 2)
        yield np.s_[y - halo:bottom + halo, x - halo:right + halo]


def round_sale_seal(ink, white):
    """Require a light circular inset and lettering inside a red outer rim."""
    h, w = ink.shape
    y, x = np.ogrid[:h, :w]
    radius = np.hypot((2*x+1-w)/w, (2*y+1-h)/h)
    center = radius < .6
    if not .08 < white[center].mean() < .55 or ink[center].mean() < .35:
        return False
    for r in np.arange(.66, .89, .01):
        ring = abs(radius-r) < .02
        if (ring.any() and white[ring].mean() > .48
                and ink[abs(radius-r+.08) < .03].mean() > .75
                and ink[abs(radius-r-.08) < .03].mean() > .65):
            return True
    return False


def red_corner_stamp_mask(image):
    """Find a red seal on a light corner even when it touches the product."""
    height, width = image.shape[:2]
    top = round(height * .34)
    if min(top, width) < 16:
        return None
    hue, saturation, value = cv2.split(cv2.cvtColor(image[:top], cv2.COLOR_BGR2HSV))
    red = ((hue <= 10) | (hue >= 170)) & (saturation >= 55) & (value >= 150)
    radius = max(1, round(min(height, width) / 300))
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (2 * radius + 1, 2 * radius + 1))
    strokes = cv2.dilate(red.astype(np.uint8), kernel)
    _, labels, stats, _ = cv2.connectedComponentsWithStats(strokes)
    white = image[:top].min(axis=2) >= 235
    mask = np.zeros((height, width), np.uint8)
    margin = 3 * radius
    for index, (x, y, w, h, _) in enumerate(stats[1:], 1):
        right, bottom = x + w, y + h
        if (max(36, .12*width) <= w <= .34*width and .86 <= h/w <= 1.14
                and min(x, width-right) <= .09*width and y <= .12*height
                and bottom < top and y >= margin):
            area = np.s_[y:bottom, x:right]
            if (white[y-margin:y, x:right].mean() > .9
                    and round_sale_seal(red[area], white[area])):
                component = (labels[area] == index).astype(np.uint8)
                hull = cv2.convexHull(cv2.findNonZero(component))
                cv2.fillConvexPoly(mask[area], hull, 255)
                continue
        on_left = right <= .23 * width
        if not ((on_left or x >= .77 * width) and .085 * height <= y <= .24 * height
                and bottom < top and .08 * width <= w <= .20 * width and .70 <= h / w <= 1.15
                and x >= margin and right + margin <= width and y >= margin):
            continue
        area = np.s_[y:bottom, x:right]
        ink = red[area]
        outer = slice(x - margin, x) if on_left else slice(right, right + margin)
        if (.15 <= ink.mean() <= .58 and white[area][~ink].mean() >= .62
                and white[y:bottom, outer].mean() >= .95
                and white[y - margin:y, x:right].mean() >= .78):
            component = (labels[area] == index).astype(np.uint8)
            outline, _ = cv2.findContours(component, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
            cv2.drawContours(mask[area], outline, -1, 255, cv2.FILLED)
    return mask if mask.any() else None


def corner_promotion_mask(image, *, flat_only=False):
    """Find red-orange promotional graphics against a mostly white corner."""
    height, width = image.shape[:2]
    top = round(height * .34)
    if min(top, width) < 16:
        return None
    preview = image[:top]
    hue, saturation, value = cv2.split(cv2.cvtColor(preview, cv2.COLOR_BGR2HSV))
    warm = ((hue <= 35) | (hue >= 170)) & (saturation >= 85) & (value >= 155)
    radius = max(2, round(min(height, width) * .008))
    kernel = cv2.getStructuringElement(
        cv2.MORPH_ELLIPSE, (2 * radius + 1, 2 * radius + 1),
    )
    joined = cv2.dilate(warm.astype(np.uint8), kernel)
    _, labels, stats, _ = cv2.connectedComponentsWithStats(joined)
    mask = np.zeros((height, width), np.uint8)
    for index, (x, y, w, h, _) in enumerate(stats[1:], 1):
        right, bottom = x + w, y + h
        at_corner = y <= .10 * height and (
            (x <= .08 * width and right <= .50 * width)
            or (right >= .92 * width and x >= .50 * width)
        )
        if not (at_corner and .12 * width <= w <= .50 * width
                and .04 * height <= h <= .30 * height and 1.45 <= w / h <= 3.5):
            continue
        left, upper = x - radius, y - radius
        right, bottom = right + radius, bottom + radius
        if left < 1 or upper < 1 or right >= width or bottom >= top:
            continue
        area = np.s_[upper:bottom, left:right]
        component = (labels[area] == index).astype(np.uint8)
        outline, _ = cv2.findContours(
            component, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE,
        )
        cv2.drawContours(component, outline, -1, 1, cv2.FILLED)
        rim_pixels = (cv2.dilate(component, np.ones((3, 3), np.uint8)) != 0)
        rim = preview[area][rim_pixels & (component == 0)]
        rim_lightness = rim.min(axis=1)
        if (not flat_only and rim.size
                and (rim_lightness >= 240).mean() >= .85
                and .35 <= warm[y:y + h, x:x + w].mean() <= .55):
            mask[area][component != 0] = 255
        if rim.size and (rim_lightness >= 240).mean() >= .94:
            patch = preview[area]
            frame = np.concatenate((patch[0], patch[-1], patch[:, 0], patch[:, -1]))
            if (frame.min(axis=1) >= 245).mean() >= .98:
                mask[area] = 255
            else:
                # Preserve stronger neutral edges of a nearby device.
                device_edge = (saturation[area] < 24) & (patch.min(axis=2) < 235)
                mask[area][(component != 0) | ~device_edge] = 255
            if left <= radius and preview[upper:bottom, :left].min() >= 240:
                mask[upper:bottom, :left] = 255
            if width - right <= radius and preview[upper:bottom, right:].min() >= 240:
                mask[upper:bottom, right:] = 255
    return mask if mask.any() else None


def blue_corner_marks(image):
    """Find blue overlaid graphics with clear background above and to the outside."""
    height, width = image.shape[:2]
    top = round(height * .24)
    if min(top, width) < 16:
        return
    pixels = image[:top]
    hue, saturation, value = cv2.split(cv2.cvtColor(pixels, cv2.COLOR_BGR2HSV))
    cyan = (hue >= 87) & (hue <= 125) & (saturation >= 40) & (value >= 140)
    kernel = np.ones((max(3, height // 85) | 1, max(3, width // 65) | 1), np.uint8)
    groups = cv2.dilate(cyan.astype(np.uint8), kernel)
    _, labels, stats, _ = cv2.connectedComponentsWithStats(groups)
    margin = max(3, round(min(height, width) * .01))
    for index, (x, y, w, h, _) in enumerate(stats[1:], 1):
        right, bottom = x + w, y + h
        on_left = right <= .29 * width
        if not ((on_left or x >= .71 * width) and margin <= y <= .075 * height
                and bottom <= .17 * height and .09 * width <= w <= .23 * width
                and .47 <= h / w <= .90 and x >= margin and right + margin <= width):
            continue
        area = np.s_[y:bottom, x:right]
        ink = cyan[area]
        outside = slice(x - margin, x) if on_left else slice(right, right + margin)
        background = np.concatenate((pixels[y-margin:y, x:right].reshape(-1, 3),
                                     pixels[y:bottom, outside].reshape(-1, 3)))
        low, median, high = np.percentile(background, (5, 50, 95), axis=0)
        if (not .12 <= ink.mean() <= .55 or
                np.mean(pixels[area][~ink].min(axis=1) >= 235) < .91 or
                low.min() < 240 or np.ptp(median) > 8 or (high - low).max() > 12):
            continue
        # Follow the ink and its halo without filling the adjacent device edge.
        selected = (pixels[area].min(axis=2) >= 225) | (
            (labels[area] == index) & (hue[area] >= 82) & (hue[area] <= 125)
            & (saturation[area] >= 5) & (value[area] >= 140)
        )
        yield area, selected, np.rint(median).astype(np.uint8)


def remove_framed_corner_badges(image, engine):
    """Remove corner badges and seals close to the edge of a product."""
    removed = False
    for area, selected, background in list(blue_corner_marks(image)):
        image[area][selected] = background
        removed = True
    if removed:
        record_engine("opencv")
    mask = red_corner_stamp_mask(image)
    for x, y, w, h, padding, light in framed_corner_badges(image, adjacent=False):
        area = np.s_[y - padding:y + h + padding, x - padding:x + w + padding]
        around = light[area]
        if min(around[:padding].mean(), around[-padding:].mean(),
               around[:, :padding].mean(), around[:, -padding:].mean()) >= 0.96:
            if mask is None:
                mask = np.zeros(image.shape[:2], dtype=np.uint8)
            mask[area] = 255
    for area in badges_with_neutral_lower_frame(image):
        if mask is None:
            mask = np.zeros(image.shape[:2], dtype=np.uint8)
        mask[area] = 255
    if mask is not None:
        image = restore_masked(image, mask, engine)
        removed = True

    for x, y, w, h, padding, light in framed_corner_badges(image, adjacent=True):
        on_right = x + w / 2 > image.shape[1] / 2
        inner_x = x - 1 if on_right else x + w
        inset = max(1, padding // 2)
        outside = slice(x + w + inset, x + w + padding) if on_right else slice(x - padding, x - inset)
        rows = slice(y, y + h)
        cols = slice(x, x + w)
        top_light = light[y - padding:y, cols].mean(axis=1)
        # JPEG color bleed from a thin frame can tint the last white row.
        if image[y-1, cols].min() >= 220 and top_light[-1] >= .7:
            top_light[-1] = 1
        top_obstructions = np.flatnonzero(top_light < 0.90)
        top_padding = padding
        if top_obstructions.size:
            top_padding -= int(top_obstructions[-1]) + 1
        bottom_light = light[y + h:y + h + padding, cols].mean()
        if light[rows, outside].mean() < 0.93:
            continue
        if bottom_light < 0.93 or not top_padding:
            if remove_badge_touching_device(image, x, y, w, h, padding, on_right, engine):
                removed = True
            continue
        background = (
            image[y - top_padding:y - top_padding // 2, cols],
            image[y + h + inset:y + h + padding, cols],
            image[rows, outside],
        )
        samples = np.concatenate([edge.reshape(-1, 3) for edge in background])
        low, median, high = np.percentile(samples, [10, 50, 90], axis=0)
        if np.ptp(median) > 12 or (high - low).max() > 15:
            continue
        # Sample only the three clear sides so the gray device edge cannot bleed into the fill.
        color = np.rint(median).astype(np.uint8)
        height_slice = slice(y - top_padding, y + h + padding)
        outer_pad = slice(x, x + w + padding) if on_right else slice(x - padding, x + w)
        # Remove the one-pixel compression halo beside the frame only where the pixel is light.
        fringe = image[height_slice, inner_x]
        fringe[fringe.min(axis=1) >= 225] = color
        image[height_slice, outer_pad] = color
        removed = True
    return image, removed


def remove_badge_touching_device(image, x, y, w, h, padding, on_right, engine):
    """Remove a stacked corner overlay when its lower edge touches the device."""
    side = slice(x - padding, x) if on_right else slice(x + w, x + w + padding)
    # The inner margin beside the badge reveals where the product starts.
    margin = image[y:y + h + padding, side]
    dark_rows = np.flatnonzero((margin.max(axis=2) < 215).mean(axis=1) > .5)
    if not dark_rows.size or dark_rows[0] < h / 3:
        return False
    boundary = y + int(dark_rows[0])
    outer = slice(x + w, x + w + padding) if on_right else slice(x - padding, x)
    samples = image[y:boundary, x + w + 2:x + w + padding] if on_right else image[
        y:boundary, x - padding:x - 2
    ]
    if not samples.size:
        samples = image[y:boundary, outer]
    samples = samples.reshape(-1, 3)
    low, median, high = np.percentile(samples, (5, 50, 95), axis=0)
    if low.min() < 235 or (high - low).max() > 12:
        return False
    color = np.rint(median).astype(np.uint8)
    left, right = x - padding, x + w + padding
    if boundary < y + h - 2 * padding:
        # The light caption can cover the silhouette as well as the colored ink.
        if engine not in ("hybrid", "lama"):
            return False
        halo = max(1, padding // 2)
        mask = np.zeros(image.shape[:2], dtype=np.uint8)
        mask[y - halo:y + h + halo, x - halo:x + w + halo] = 255
        restored = restore_with_lama(image, mask)
        if restored is None or np.array_equal(restored, image):
            return False
        image[:] = restored
    else:
        image[y:boundary, left:right] = color
    # For a shallow overlap only the colored pixels need repair.
    if y + h - 2 * padding <= boundary < y + h:
        lower = image[boundary:y + h, x:x + w]
        saturation = cv2.cvtColor(lower, cv2.COLOR_BGR2HSV)[:, :, 1]
        mask = np.zeros(image.shape[:2], dtype=np.uint8)
        mask[boundary:y + h, x:x + w] = (saturation >= 28).astype(np.uint8) * 255
        if mask.any():
            image[:] = cv2.inpaint(image, mask, 3, cv2.INPAINT_NS)

    # With the badge gone, the edge detector can see the separated logo above it.
    residual = edge_watermark_mask(image)
    if residual is not None:
        _, labels, stats, _ = cv2.connectedComponentsWithStats(residual)
        for index, (lx, ly, lw, lh, _) in enumerate(stats[1:], 1):
            overlap = min(x + w, lx + lw) - max(x, lx)
            if -padding <= y - (ly + lh) <= 2 * padding and overlap >= .7 * w:
                region = np.s_[ly:ly + lh, lx:lx + lw]
                image[region][labels[region] == index] = color
    record_engine("opencv")
    return True


def add_pale_border_mask(mask, pale, light_background, saturation, *, require_margin=False):
    """Pick out faint footer lettering and corner graphics against light backgrounds."""
    height, width = mask.shape
    kernel = cv2.getStructuringElement(cv2.MORPH_RECT, (max(3, width // 45), 3))
    grouped = cv2.dilate(pale.astype(np.uint8), kernel)
    _, _, stats, _ = cv2.connectedComponentsWithStats(grouped)

    for x, y, w, h, area in stats[1:]:
        if area < max(12, width * height // 5000):
            continue
        footer = y >= 0.84 * height and w >= 0.12 * width and h <= 0.085 * height
        corner = (
            (x + w <= 0.25 * width or x >= 0.75 * width)
            and (y + h <= 0.24 * height or y >= 0.83 * height)
            and max(w / width, h / height) <= 0.24
        )
        if not footer and not corner:
            continue
        pad = max(2, min(height, width) // 150)
        if require_margin and min(x, y, width - x - w, height - y - h) < pad:
            continue
        left, top = max(0, x - pad), max(0, y - pad)
        right, bottom = min(width, x + w + pad), min(height, y + h + pad)
        known_mark = mask[top:bottom, left:right] != 0
        patch = light_background[top:bottom, left:right] | known_mark
        if footer:
            # Test the background around the text separately from its darker strokes.
            box = np.s_[y - top:y - top + h, x - left:x - left + w]
            surrounding = np.ones_like(patch)
            surrounding[box] = False
            if patch[surrounding].mean() < 0.95:
                # Verify a line of glyphs before relaxing the margin above a footer.
                if (w < max(.22 * width, 4 * h) or top == y or bottom == y + h
                        or left == x or right == x + w):
                    continue
                surrounding[:y - top] = False
                inside = patch[box] | pale[y:y + h, x:x + w]
                if patch[surrounding].mean() < .97 or inside.mean() < .985:
                    continue
                ink = pale[y:y + h, x:x + w] & (saturation[y:y + h, x:x + w] >= 12)
                glyphs = np.pad(ink.astype(np.uint8), ((h // 4, h // 4), (0, 0)))
                if has_aligned_glyphs(glyphs, *glyphs.shape):
                    mask[y:bottom, left:right] = 255
                continue
            patch[box] |= pale[y:y + h, x:x + w]
        if patch.mean() < 0.95:
            continue
        mask[top:bottom, left:right] = 255


def review_watermark_mask(image, template, stamp, *, require_margin=False, original=None):
    """Re-scan the result for suspected watermark pixels."""
    height, width = image.shape[:2]
    scale = min(1, 640 / max(height, width))
    w, h = max(1, round(width * scale)), max(1, round(height * scale))
    preview = cv2.resize(image, (w, h), interpolation=cv2.INTER_AREA)
    edge = edge_watermark_mask(preview, require_margin=require_margin)
    review = np.zeros((h, w), dtype=np.uint8) if edge is None else edge
    for detect in (
        text_watermark_mask, footer_banner_mask, red_corner_stamp_mask,
        corner_promotion_mask,
    ):
        mask = detect(preview)
        if mask is not None:
            review |= mask
    for area, selected, _ in blue_corner_marks(preview):
        review[area][selected] = 255
    for x, y, bw, bh, _, _ in framed_corner_badges(preview, adjacent=True):
        review[y:y + bh, x:x + bw] = 255
    banner = translucent_footer_banner(preview)
    if banner is not None:
        left, top, right, bottom = banner
        review[top:bottom, left:right] = 255
    if stamp is not None and has_stamp_residue(image, stamp, original):
        left, top, right, bottom = stamp.bounds
        review[round(top * h / height):round(bottom * h / height),
               round(left * w / width):round(right * w / width)] = 255
    if template is not None:
        mark_template_residue(review, preview, template, scale)
    return review, edge is not None


def watermark_review_regions(review):
    """Report suspected regions in per-mille coordinates."""
    h, w = review.shape
    kernel = np.ones((max(3, h // 42), max(3, w // 36)), dtype=np.uint8)
    _, _, stats, _ = cv2.connectedComponentsWithStats(cv2.dilate(review, kernel))
    regions = sorted(stats[1:], key=lambda row: row[4], reverse=True)[:8]
    return [
        [round(x * 1000 / w), round(y * 1000 / h),
         round((x + bw) * 1000 / w) - round(x * 1000 / w),
         round((y + bh) * 1000 / h) - round(y * 1000 / h)]
        for x, y, bw, bh, _ in regions
    ]


def review_detector_output(original, result, marks, review):
    """Check the final image without erasing product labels on a second pass."""
    if original.shape != result.shape:
        return False
    try:
        boxes = watermark_models.detect(result)
    except Exception:
        logging.exception("YOLO verification failed")
        return False
    changed = cv2.absdiff(original, result).max(axis=2) > 12
    supported = (marks != 0) | changed
    suspected = ((boxes != 0) & supported).astype(np.uint8) * 255
    review |= cv2.resize(suspected, review.shape[::-1], interpolation=cv2.INTER_NEAREST)
    return True


def verify_watermark_output(original, result, template=None, *, check_yolo=False, alpha=None):
    """Check the final pixels and the original before an image can be saved."""
    marks = edge_watermark_mask(original)
    if marks is None:
        marks = np.zeros(original.shape[:2], np.uint8)
    seal = red_corner_stamp_mask(original)
    if seal is not None:
        marks |= seal
    promotion = corner_promotion_mask(original)
    if promotion is not None:
        marks |= promotion
    banner = translucent_footer_banner(original)
    if banner is not None:
        left, top, right, bottom = banner
        marks[top:bottom, left:right] = 255
    for area, selected, _ in blue_corner_marks(original):
        marks[area][selected] = 255
    for x, y, w, h, _, _ in framed_corner_badges(original, adjacent=True):
        marks[y:y + h, x:x + w] = 255
    if template is not None:
        template_marks = template_mask(original, template)
        if template_marks is not None:
            marks |= template_marks
    review, ocr_completed = compare_images(original, result, marks)
    detector_ok = not check_yolo or review_detector_output(original, result, marks, review)
    fresh_scan, _ = review_watermark_mask(result, template, None)
    review |= cv2.resize(fresh_scan, review.shape[::-1], interpolation=cv2.INTER_NEAREST)
    repeated_logo = repeat_review_mask(original, result)
    if repeated_logo is not None:
        review |= cv2.resize(repeated_logo, review.shape[::-1], interpolation=cv2.INTER_NEAREST)
    faint_scan_completed = check_faint_text(result, review)
    if alpha is not None:
        review[cv2.resize(alpha, review.shape[::-1], interpolation=cv2.INTER_AREA) == 0] = 0
    regions = watermark_review_regions(review)
    return regions, "review" if regions else "clear" if detector_ok and ocr_completed and faint_scan_completed else "unknown"


def add_footer_review(review, original, result, banner):
    height, width = original.shape[:2]
    h, w = review.shape
    for left, top, right, bottom in footer_residues(original, result, banner):
        review[top * h // height:(bottom * h + height - 1) // height,
               left * w // width:(right * w + width - 1) // width] = 255


def footer_residues(original, result, banner):
    return [
        bounds for detect in (footer_tile_residue, footer_text_residue)
        if (bounds := detect(original, result, banner)) is not None
    ]


def footer_mask(image, regions):
    mask = np.zeros(image.shape[:2], dtype=np.uint8)
    for left, top, right, bottom in regions:
        mask[top:bottom, left:right] = 255
    return mask


def restore_footer_hybrid(image, banner, detections=None, original=None):
    result = image.copy()
    repair = np.zeros(image.shape[:2], np.uint8)
    source = original if original is not None else image
    if slanted_edges_cross_tile(source, banner):
        # Keep original edge context on both sides of the translucent band.
        left, top, right, bottom = banner
        inset = max(1, round((bottom-top)*.04))
        side = max(1, round((bottom-top)*.055))
        region = (left+side if left else left, top+inset,
                  right-side if right < image.shape[1] else right, bottom-inset)
        selected = footer_mask(image, [region])
        candidate = restore_with_lama(source, selected)
        if candidate is not None:
            outside = footer_mask(image, [banner]) == 0
            candidate[outside] = image[outside]
        if candidate is not None and not footer_residues(image, candidate, banner):
            return candidate
    if restore_translucent_strip(result, banner, repair):
        # Only extend confirmed letter strokes inside a detector proposal.
        if detections is not None and repair.any():
            extra = cv2.dilate(repair, np.ones((3, 3), np.uint8))
            repair |= extra & detections & footer_mask(image, [banner])
            candidate = restore_with_lama(result, repair)
            if candidate is not None:
                result = candidate
        record_engine("opencv")
        residues = footer_residues(image, result, banner)
        if residues:
            candidate = restore_with_lama(result, footer_mask(result, residues))
            if candidate is not None and not footer_residues(image, candidate, banner):
                return candidate
        return result

    mask = footer_mask(image, [banner])
    guided = guide_flat_footer_surface(result, mask, banner)
    # Exclude the banner seam from the model context during resampling.
    # Only copy generated pixels inside the original confirmed bounds.
    pad = max(2, round((banner[3] - banner[1]) * .065))
    context_mask = cv2.dilate(mask, np.ones((2 * pad + 1,) * 2, np.uint8))
    candidate = restore_with_lama(result, context_mask)
    if candidate is not None:
        candidate[mask == 0] = image[mask == 0]
    if candidate is not None and not footer_residues(image, candidate, banner):
        if guided:
            record_engine("opencv")
        return candidate
    if guided:
        result = image.copy()
    repair_translucent_footer(result, banner)
    record_engine("opencv")
    if candidate is not None and len(footer_residues(image, candidate, banner)) < len(
        footer_residues(image, result, banner)
    ):
        return candidate
    return result


def retry_edge_residue(image, original_mask, original=None):
    """Repair a remaining edge mark with support from the original detection."""
    residual = edge_watermark_mask(image)
    if residual is None:
        return None
    padding = max(2, round(min(image.shape[:2]) * .008))
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (2 * padding + 1,) * 2)
    nearby = cv2.dilate(original_mask, kernel)
    _, labels, stats, _ = cv2.connectedComponentsWithStats(residual)
    repair = np.zeros_like(residual)
    result = image.copy()
    removed_corner = False
    height, width = residual.shape
    original_seal = red_corner_stamp_mask(original) if original is not None else None
    seal_halo = cv2.dilate(original_seal, kernel, iterations=2) if original_seal is not None else None
    for index, (x, y, w, h, area) in enumerate(stats[1:], 1):
        region = np.s_[y:y + h, x:x + w]
        component = labels[region] == index
        if (seal_halo is not None and np.any(seal_halo[region][component])
                and image[region][component].min() >= 240):
            # Inpainting a seal can leave a faint shadow on the nearby white background.
            pixels = image[region][component]
            background = np.rint(np.percentile(pixels, 95, axis=0)).astype(np.uint8)
            if background.min() >= 248 and np.ptp(background) <= 5:
                result[region][component] = background
                removed_corner = True
                continue
        if np.count_nonzero(original_mask[region][component]) >= .30 * area:
            repair[region][component & (nearby[region] != 0)] = 255
        elif (y + h <= .20 * height and (x >= .72 * width or x + w <= .28 * width)
              and padding <= x and x + w + padding <= width
              and padding <= y and np.any(nearby[region][component])):
            # An adjacent badge can hide a corner logo from the first scan.
            # Only restore it here when all four sides show the same light background.
            patch = image[y - padding:y + h + padding, x - padding:x + w + padding]
            ring = np.ones(patch.shape[:2], dtype=bool)
            ring[padding:-padding, padding:-padding] = False
            low, median, high = np.percentile(patch[ring], (5, 50, 95), axis=0)
            if low.min() >= 235 and (high - low).max() <= 12:
                result[region][component] = np.rint(median).astype(np.uint8)
                removed_corner = True
    if repair.any():
        return restore_masked(result, repair, "opencv", opencv_method=cv2.INPAINT_NS)
    if removed_corner:
        record_engine("opencv")
        return result
    return None


def retry_stamp_residue(image, stamp):
    """Repair the matched strokes without filling the whole review rectangle."""
    left, top, right, bottom = stamp.bounds
    shape = stamp.shape
    strokes = cv2.resize(shape, (right - left, bottom - top)) > .35
    kernel = np.ones((3, 3), dtype=np.uint8)
    repair = cv2.dilate(strokes.astype(np.uint8), kernel)
    if not repair.any():
        return None
    mask = np.zeros(image.shape[:2], dtype=np.uint8)
    mask[top:bottom, left:right] = repair * 255
    return restore_with_lama(image, mask)


def dark_stamp_echo_mask(image, original, stamp):
    """Find a nearby copy of the confirmed strokes on dark device surfaces."""
    left, top, right, bottom = stamp.bounds
    shape = cv2.resize(stamp.shape, (right - left, bottom - top))
    height, width = shape.shape
    dx, dy = round(width * .065), round(height * .18)
    if min(dx, dy) < 3:
        return None
    image_height, image_width = image.shape[:2]
    y0, y1 = max(0, top - dy), min(image_height, bottom + dy)
    x0, x1 = max(0, left - dx), min(image_width, right + dx)
    window = np.s_[y0:y1, x0:x1]
    blue, green, red = cv2.split(image[window].astype(np.float32))
    cast = blue - red
    detail = cast - cv2.GaussianBlur(cast, (0, 0), 4)
    dark = (np.maximum(blue, np.maximum(green, red)) <= 95) & (blue >= green)
    source = original[window].astype(np.float32)
    original_cast = source[:, :, 0] - source[:, :, 2]
    original_detail = original_cast - cv2.GaussianBlur(original_cast, (0, 0), 4)
    best = None
    best_score = .27
    # A coarse search is enough to localize the echo, then the color mask
    # below confines the repair to pixels with a visible blue cast.
    for y in range(0, y1 - y0 - height + 1, 2):
        for x in range(0, x1 - x0 - width + 1, 2):
            if abs(y + y0 - top) < max(4, height // 20):
                continue
            area = np.s_[y:y + height, x:x + width]
            visible = dark[area][::2, ::2]
            guide = shape[::2, ::2][visible]
            if np.count_nonzero(guide > .55) < 30:
                continue
            guide -= guide.mean()
            trace = detail[area][::2, ::2][visible]
            trace -= trace.mean()
            score = np.dot(guide, trace) / max(.001, np.linalg.norm(guide) * np.linalg.norm(trace))
            if score <= best_score or np.dot(guide, trace) < 4 * np.dot(guide, guide):
                continue
            before = original_detail[area][::2, ::2][visible]
            before -= before.mean()
            if np.dot(guide, before) >= .22 * np.linalg.norm(guide) * np.linalg.norm(before):
                best, best_score = area, score
    if best is None:
        return None
    strokes = cv2.dilate((shape > .25).astype(np.uint8), np.ones((9, 9), np.uint8)) != 0
    blue_trace = dark[best] & (cast[best] >= 9) & (original_cast[best] >= 10)
    count, labels, stats, _ = cv2.connectedComponentsWithStats(blue_trace.astype(np.uint8))
    overlap = np.bincount(labels[strokes], minlength=count)
    supported = (overlap >= 6) & (overlap >= .25 * stats[:, cv2.CC_STAT_AREA])
    supported[0] = False
    mask = np.zeros(image.shape[:2], dtype=np.uint8)
    gray_surface = (
        (red[best] >= 120) & (blue[best] >= green[best] + 2)
        & (cast[best] >= 12) & (cast[best] <= 45) & (original_cast[best] >= 12)
    )
    mask[window][best] = (supported[labels] | (strokes & gray_surface)) * 255
    return mask if np.count_nonzero(mask) >= 30 else None


def repair_stamp_on_saturated_pixels(image, original, stamp):
    left, top, right, bottom = stamp.bounds
    area = np.s_[top:bottom, left:right]
    shape = cv2.resize(stamp.shape, (right - left, bottom - top))
    saturated = np.ptp(original[area], axis=2) > 55
    if np.count_nonzero((shape > .55) & saturated) < 35:
        return image, False
    # The match was confirmed on the background but reverse blending skipped
    # the saturated pixels. Repair the matching strokes on that surface.
    strokes = cv2.dilate((shape > .25).astype(np.uint8), np.ones((3, 3), np.uint8))
    mask = np.zeros(image.shape[:2], dtype=np.uint8)
    mask[area] = (strokes & saturated) * 255
    candidate = restore_with_lama(image, mask)
    if candidate is None or np.array_equal(candidate[area], image[area]):
        return image, True
    return candidate, False


def mark_template_residue(review, preview, template, scale):
    """Check the provided sample at a lower similarity after processing."""
    height, width = template.shape[:2]
    w, h = max(1, round(width * scale)), max(1, round(height * scale))
    if min(w, h) < 4 or w > preview.shape[1] or h > preview.shape[0]:
        return
    sample = cv2.resize(template, (w, h), interpolation=cv2.INTER_AREA)
    if sample.std(axis=(0, 1)).max() < 5:
        return
    scores = cv2.matchTemplate(preview, sample, cv2.TM_CCOEFF_NORMED)
    for _ in range(8):
        _, confidence, _, (x, y) = cv2.minMaxLoc(scores)
        if confidence < 0.82:
            break
        review[y:y + h, x:x + w] = 255
        scores[max(0, y - h // 2):y + h // 2 + 1, max(0, x - w // 2):x + w // 2 + 1] = -1


class WatermarkModelError(RuntimeError):
    pass


def refine_strokes(image, mask, detections):
    """Include adjacent contrasting ink, never a whole YOLO rectangle."""
    if mask is None or detections is None or not detections.any():
        return mask
    kernel = np.ones((3, 3), np.uint8)
    nearby = cv2.dilate(mask, kernel) & detections
    gray = cv2.cvtColor(image, cv2.COLOR_BGR2GRAY)
    contrast = cv2.morphologyEx(gray, cv2.MORPH_GRADIENT, kernel)
    nearby[contrast < 12] = 0
    return mask | nearby


def complete_opencv_repair(original, restored, detections):
    """Use LaMA on changed ink when a specialized OpenCV path did all repairs."""
    delta = cv2.absdiff(original, restored).max(axis=2)
    selected = (delta >= 24) | ((detections != 0) & (delta >= 8))
    if not selected.any():
        selected = delta > 0
    if not selected.any():
        return restored
    candidate = restore_with_lama(restored, selected.astype(np.uint8) * 255)
    if candidate is None:
        return restored
    # Retain measured colors where reconstruction disagrees with the surface.
    difference = cv2.absdiff(restored, candidate).max(axis=2)
    blend = selected & (difference <= 24)
    result = restored.copy()
    result[blend] = cv2.addWeighted(restored, .5, candidate, .5, 0)[blend]
    return result


def watermark_source(value):
    # Keep normal decoding (including EXIF orientation) for opaque photographs.
    if value.startswith(("/9j/", "Qk")):
        return decode(value), None
    raw = decode(value, cv2.IMREAD_UNCHANGED)
    if raw.ndim == 3 and raw.shape[2] == 4:
        if raw.dtype == np.uint16:
            raw = cv2.convertScaleAbs(raw, alpha=1 / 257)
        if raw[:, :, 3].min() < 255:
            return visible_colors(raw), raw
    return decode(value), None


def visible_colors(image):
    if image.ndim != 3 or image.shape[2] != 4:
        return image
    opacity = image[:, :, 3:].astype(np.float32) / 255
    return np.rint(image[:, :, :3] * opacity + 255 * (1 - opacity)).astype(np.uint8)


def restore_transparency(restored, source, url):
    result = source.copy()
    alpha = result[:, :, 3]
    opaque = alpha == 255
    result[opaque, :3] = restored[opaque]
    if url is not None:
        # Reconstruct the overlap from device colours, excluding the white matte.
        x, y, w, h = cv2.boundingRect(url)
        area = np.s_[max(0, y-h):y+2*h, max(0, x-h):x+w+h]
        marked = url[area] != 0
        body = alpha[area] >= 200
        if (marked & body).any() and (body & ~marked).any():
            fill = (~body | marked).astype(np.uint8)
            repaired = cv2.inpaint(source[area][:, :, :3], fill, 3, cv2.INPAINT_NS)
            result[area][marked & body, :3] = repaired[marked & body]
        alpha[area][marked & ~body] = 0
    return result


def remove_watermark(image, template, engine="opencv", brush_mask=None, source=None):
    if engine != "hybrid":
        return process_watermark(image, template, engine, brush_mask, None, source)
    try:
        detections = watermark_models.detect(image)
    except Exception as error:
        raise WatermarkModelError("Không chạy được YOLO.") from error
    used = {"yolo", "opencv"}
    parent = processing_engines.get()
    token = processing_engines.set(used)
    try:
        return process_watermark(image, template, engine, brush_mask, detections, source)
    finally:
        processing_engines.reset(token)
        if parent is not None:
            parent.update(used)


def process_watermark(image, template, engine, brush_mask, detections, source):
    original = image
    small_text = None
    automatic = template is None and brush_mask is None
    url = blue_corner_url_mask(image, source[:, :, 3]) if automatic and source is not None else None
    promotion = corner_promotion_mask(image) if automatic else None
    promotion_overlap = None
    if promotion is not None:
        flat = corner_promotion_mask(image, flat_only=True)
        overlapping = promotion.copy()
        if flat is not None:
            overlapping[flat != 0] = 0
        image = image.copy()
        if flat is not None:
            image[flat != 0] = 255
        if overlapping.any():
            nearby = cv2.dilate(overlapping, np.ones((5, 5), np.uint8))
            gray = cv2.cvtColor(image, cv2.COLOR_BGR2GRAY)
            promotion_overlap = (nearby != 0) & (overlapping == 0) & (gray < 220)
            image = restore_masked(image, overlapping, "opencv")
        record_engine("opencv")
    banner = translucent_footer_banner(image) if automatic else None
    if brush_mask is not None:
        height, width = image.shape[:2]
        mask_height, mask_width = brush_mask.shape
        # Allow one pixel of rounding on the browser's scaled canvas.
        if abs(mask_height * width - mask_width * height) > max(height, width):
            raise ValueError("Vùng tô không khớp với ảnh đang xem.")
        mask = cv2.resize(brush_mask, (width, height), interpolation=cv2.INTER_NEAREST)
        mask = np.where(mask > 0, 255, 0).astype(np.uint8)
        if not mask.any():
            raise ValueError("Tô lên phần watermark còn sót.")
    elif template is not None:
        mask = template_mask(image, template)
    else:
        # A clipped shape elsewhere in the photo may be a sign or part of a device.
        mask = edge_watermark_mask(image, require_margin=banner is not None)
        if mask is None and banner is None:
            small_text = small_margin_strokes(image)
            mask = small_text
        if small_text is None:
            mask = refine_strokes(image, mask, detections)
        if url is not None:
            mask = url if mask is None else cv2.bitwise_or(mask, url)

    outlined = outlined_domain_mask(image, detections) if automatic else None
    if automatic and outlined is None:
        outlined = compressed_url_mask(image)
    joint_banner = outlined is not None and banner is not None
    if outlined is not None:
        if joint_banner:
            outlined |= footer_mask(image, [banner])
        if mask is not None:
            outlined |= mask
        mask = outlined

    if mask is None:
        restored = image.copy()
    elif outlined is not None:
        restored = restore_masked(image, mask, engine)
    elif automatic:
        restored = restore_flat_edges(image, mask, engine)
    else:
        restored = restore_masked(image, mask, engine)

    tiled = tiled_light_pattern(image) if automatic else None
    if tiled is not None:
        opacity, predicted = tiled
        for layer in tiled:
            if mask is not None:
                layer[mask != 0] = 0
            if banner is not None:
                left, top, right, bottom = banner
                layer[top:bottom, left:right] = 0
        restored = undo_light_overlay(restored, opacity, predicted)
    stamp = remove_repeated_watermark(image, restored, mask) if automatic and tiled is None else None
    center_processed = outlined is not None or stamp is not None or tiled is not None
    if center_processed:
        record_engine("opencv")
    if automatic and not center_processed:
        strokes = text_watermark_mask(image)
        if strokes is not None:
            restored = restore_masked(restored, strokes, engine, opencv_method=cv2.INPAINT_NS)
            center_processed = True
    # Process these overlays separately so they cannot supply a center logo template.
    border_overlays = False
    if automatic:
        restored, border_overlays = remove_framed_corner_badges(restored, engine)
        border_overlays |= promotion is not None
        if banner is None and (mask is not None or border_overlays or center_processed):
            banner = translucent_footer_banner(restored)
        if banner is None:
            footer = footer_banner_mask(restored)
            if footer is not None:
                restored = restore_masked(restored, footer, engine)
                border_overlays = True
        if banner is not None and not joint_banner:
            if engine == "opencv":
                repair_translucent_footer(restored, banner)
                record_engine("opencv")
            elif engine == "hybrid":
                logos = matching_footer_logos(original, banner)
                if logos is not None:
                    clean = cv2.inpaint(restored, logos, 5, cv2.INPAINT_NS)
                    candidate = restore_masked(clean, logos, engine)
                    agree = cv2.absdiff(candidate, clean).max(axis=2) < 15
                    if agree[logos != 0].mean() > .98:
                        clean[agree] = candidate[agree]
                    restored = clean
                previous = restored
                restored = restore_footer_hybrid(previous, banner, detections, original)
                recover_footer_silhouette(previous, restored, banner)
                preserve_strip_details(original, restored, banner)
                retain_print_under_tile(original, restored, banner)
                smooth_upper_caption(original, restored, banner)
            else:
                restored = restore_masked(restored, footer_mask(image, [banner]), engine)
            border_overlays = True
    # A previous detector may have removed only part of a multi-region mark.
    strokes = pale_overlay_mask(original, detections) if automatic else None
    if strokes is not None and banner is not None:
        # Do not repaint pale product details inside the repaired strip.
        strokes[footer_mask(original, [banner]) != 0] = 0
    if strokes is not None and strokes.any():
        # Keep bright glyphs from bleeding into LaMA context during resizing.
        base = cv2.inpaint(restored, strokes, 3, cv2.INPAINT_NS)
        candidate = restore_masked(base, strokes, engine)
        # Reject invented high-contrast details on a smooth background.
        agree = cv2.absdiff(candidate, base).max(axis=2) <= 10
        restored = base.copy()
        restored[agree] = candidate[agree]
        border_overlays = True
    if mask is None and not border_overlays and not center_processed:
        return None, "none", None
    if engine == "hybrid" and "lama" not in processing_engines.get():
        restored = complete_opencv_repair(original, restored, detections)
        if "lama" not in processing_engines.get() and np.any(original != restored):
            raise WatermarkModelError("Không chạy được LaMA để phục hồi ảnh.")
    if small_text is not None:
        # Remove JPEG colour bleed without widening the inpainted area.
        nearby = cv2.dilate(small_text, np.ones((5, 5), np.uint8)) != 0
        blue, green, red = cv2.split(restored)
        spill = nearby & (blue > red) & (blue > green)
        x, y, w, h = cv2.boundingRect(small_text)
        backdrop = original[y+h:y+h+3, x:x+w]
        if y >= 3 and np.all(small_text[y:y+h, x:x+w]):
            above = np.median(original[y-3:y, x:x+w], axis=0)
            below = np.median(backdrop, axis=0)
            base = cv2.GaussianBlur(np.linspace(above, below, h), (9, 1), 2)
            if y >= h:
                sample = original[y-h:y, x:x+w].astype(np.float32)
                texture = sample - cv2.GaussianBlur(sample, (5, 5), 1)
                base += np.clip(texture, -3, 3)
            restored[y:y+h, x:x+w] = np.rint(base.clip(0, 255))
        elif backdrop.size and np.percentile(backdrop, 95) < 45:
            # Use the measured margin colour to avoid bleeding from nearby feet.
            restored[small_text != 0] = np.median(backdrop, axis=(0, 1))
        else:
            restored[spill] = green[spill, None]
    tiled_residue = None
    if tiled is not None:
        restored, tiled_residue = retry_tiled_light_residue(restored, *tiled)
    saturated_review = False
    if stamp is not None and stamp.pale_only and engine in ("hybrid", "lama"):
        restored, saturated_review = repair_stamp_on_saturated_pixels(restored, image, stamp)
    review, has_edge_residue = review_watermark_mask(
        restored, template, stamp, require_margin=banner is not None, original=image,
    )
    colored_review = stamp is not None and stamp.colored_surface
    if stamp is not None and not stamp.dark_only and engine == "hybrid":
        if colored_review or has_stamp_residue(restored, stamp, image):
            candidate = retry_stamp_residue(restored, stamp)
            if candidate is not None:
                before = stamp_blue_trace(restored, image, stamp)
                after = stamp_blue_trace(candidate, image, stamp)
                if not has_stamp_residue(candidate, stamp, image) or (before >= 4 and after <= .55 * before):
                    followup, followup_edge = review_watermark_mask(
                        candidate, template, stamp, require_margin=banner is not None, original=image,
                    )
                    if not np.any((followup != 0) & (review == 0)):
                        restored, review, has_edge_residue = candidate, followup, followup_edge
                        colored_review = False
    if automatic and mask is not None and has_edge_residue:
        candidate = retry_edge_residue(restored, mask, image)
        if candidate is not None and banner is not None:
            protected = footer_mask(image, [banner]) != 0
            candidate[protected] = restored[protected]
        if candidate is not None:
            followup, _ = review_watermark_mask(
                candidate, template, stamp, require_margin=banner is not None, original=image,
            )
            if np.count_nonzero(followup) < np.count_nonzero(review) and not np.any(
                (followup != 0) & (review == 0)
            ):
                restored, review = candidate, followup
    if stamp is not None and not stamp.dark_only and engine == "hybrid":
        echo = dark_stamp_echo_mask(restored, image, stamp)
        echo_to_review = echo
        for _ in range(2):
            if echo is None:
                break
            candidate = restored.copy()
            blue = candidate[:, :, 0]
            red = candidate[:, :, 2]
            green = candidate[:, :, 1]
            selected = echo != 0
            # Keep luminance and the red digits while correcting the blue cast.
            cyan = np.maximum(blue[selected].astype(np.int16) - red[selected] - 5, 0)
            red[selected] = red[selected] + cyan // 3
            blue[selected] = blue[selected] - (2 * cyan + 2) // 3
            green[selected] = np.minimum(green[selected], red[selected] + 5)
            remaining = dark_stamp_echo_mask(candidate, image, stamp)
            if remaining is not None and np.count_nonzero(remaining) >= np.count_nonzero(echo):
                break
            restored, echo = candidate, remaining
            record_engine("opencv")
        if echo_to_review is not None:
            # Chroma correction can still leave a luminance outline.
            review |= cv2.resize(echo_to_review, review.shape[::-1], interpolation=cv2.INTER_AREA)
    if promotion_overlap is not None:
        review |= cv2.resize(
            promotion_overlap.astype(np.uint8) * 255, review.shape[::-1],
            interpolation=cv2.INTER_AREA,
        )
    if banner is not None:
        add_footer_review(review, image, restored, banner)
    if tiled_residue is not None:
        review |= cv2.resize(tiled_residue, review.shape[::-1], interpolation=cv2.INTER_AREA)
    if colored_review or saturated_review:
        left, top, right, bottom = stamp.bounds
        height, width = image.shape[:2]
        h, w = review.shape
        review[top * h // height:(bottom * h + height - 1) // height,
               left * w // width:(right * w + width - 1) // width] = 255
    if source is not None:
        restored = restore_transparency(restored, source, url)
        visible = cv2.resize(restored[:, :, 3], review.shape[::-1], interpolation=cv2.INTER_AREA)
        review[visible == 0] = 0
    success, encoded = cv2.imencode(".webp", restored, [cv2.IMWRITE_WEBP_QUALITY, 101])
    if not success:
        raise ValueError("Không tạo được ảnh kết quả.")
    coverage = "border" if automatic and not center_processed else "detected"
    return encoded.tobytes(), coverage, watermark_review_regions(review)


class Handler(BaseHTTPRequestHandler):
    """Serve a health check and one bounded image operation at a time."""

    def setup(self):
        super().setup()
        self.connection.settimeout(30)

    def reply(self, status, body=b"", content_type="application/json", coverage=None,
              review=None, engines=(), review_status=None):
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        if coverage is not None:
            self.send_header("X-Watermark-Coverage", coverage)
        if engines:
            self.send_header("X-Image-Engine", ",".join(sorted(engines)))
        if review is not None:
            self.send_header("X-Watermark-Review", review_status or ("review" if review else "clear"))
            self.send_header("X-Watermark-Regions", json.dumps(review, separators=(",", ":")))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        self.reply(200 if self.path == "/health" else 404)

    def do_POST(self):
        if self.path not in ("/inpaint", "/background", "/verify"):
            return self.reply(404)
        engine = None
        engines = set()
        used_token = processing_engines.set(engines)
        unavailable_token = unavailable_engines.set(set())
        try:
            length = int(self.headers.get("Content-Length", "0"))
            if not 0 < length <= MAX_REQUEST_BYTES:
                return self.reply(413)
            payload = json.loads(self.rfile.read(length))
            if not isinstance(payload, dict):
                raise ValueError("Yêu cầu ảnh không hợp lệ.")
            if self.path == "/background":
                image = change_background(
                    decode(payload["image"], cv2.IMREAD_UNCHANGED),
                    payload.get("background"), payload.get("engine", "opencv"),
                    payload.get("region"),
                )
                success, encoded = cv2.imencode(".png", image)
                if not success:
                    raise ValueError("Không tạo được ảnh PNG.")
                return self.reply(200, encoded.tobytes(), "image/png")
            original, source = watermark_source(payload["image"])
            if self.path == "/verify":
                result, rgba = watermark_source(payload["result"])
                regions, status = verify_watermark_output(
                    original, result, check_yolo=True,
                    alpha=rgba[:, :, 3] if rgba is not None else None,
                )
                return self.reply(200, review=regions, review_status=status)
            engine = payload.get("engine") or "hybrid"
            if engine not in ("opencv", "lama", "iopaint", "hybrid"):
                raise ValueError("Công cụ xử lý ảnh không hợp lệ.")
            template = decode(payload["template"]) if payload.get("template") else None
            brush = decode(payload["mask"], cv2.IMREAD_GRAYSCALE) if payload.get("mask") else None
            output, coverage, review = remove_watermark(original, template, engine, brush, source)
            result = original if source is None else source
            if output:
                result = cv2.imdecode(np.frombuffer(output, np.uint8), cv2.IMREAD_UNCHANGED)
            if template is None and brush is None and source is None:
                repaired = repair_footer_domains(result)
                tinted = repair_tinted_domains(result if repaired is None else repaired)
                if tinted is not None:
                    repaired = tinted
                if repaired is not None:
                    result = repaired
                    success, encoded = cv2.imencode(
                        ".webp", result, [cv2.IMWRITE_WEBP_QUALITY, 101],
                    )
                    if not success:
                        raise ValueError("Không tạo được ảnh kết quả.")
                    if output is None:
                        coverage = "border"
                    output = encoded.tobytes()
                    record_engine("opencv")
            checked_regions, checked_status = verify_watermark_output(
                original, visible_colors(result), template, check_yolo=engine == "hybrid",
                alpha=result[:, :, 3] if result.shape[2] == 4 else None,
            )
            review = list(dict.fromkeys(tuple(region) for region in [*(review or []), *checked_regions]))
            review_status = "review" if review else checked_status
            if output is None and (review_status != "clear" or payload.get("retain_clean") is True):
                unchanged = source if source is not None else original
                success, encoded = cv2.imencode(".webp", unchanged, [cv2.IMWRITE_WEBP_QUALITY, 101])
                if not success:
                    raise ValueError("Không tạo được ảnh kết quả.")
                output = encoded.tobytes()
        except (BrokenPipeError, ConnectionResetError):
            return
        except WatermarkModelError as error:
            logging.exception("Watermark processing failed")
            return self.reply(503, json.dumps({"error": str(error)}).encode())
        except BackgroundEngineError as error:
            self.log_error("Background engine failed: %s", type(error.__cause__).__name__)
            return self.reply(503, json.dumps({"error": str(error)}).encode())
        except (KeyError, ValueError, TypeError, cv2.error) as error:
            reason = str(error) if type(error) is ValueError else "Dữ liệu ảnh không hợp lệ."
            return self.reply(422, json.dumps({"error": reason}).encode())
        except Exception as error:
            self.log_error("Image backend failed: %s", type(error).__name__)
            return self.reply(503, json.dumps({
                "error": "Công cụ chỉnh ảnh chưa sẵn sàng. Kiểm tra Simple LaMa hoặc IOPaint."
            }).encode())
        finally:
            processing_engines.reset(used_token)
            unavailable_engines.reset(unavailable_token)
        if output is None:
            return self.reply(204, review=review, review_status=review_status)
        self.reply(200, output, "image/webp", coverage, review, engines, review_status)


if __name__ == "__main__":
    with HTTPServer(("127.0.0.1", int(os.environ.get("IMAGE_PROCESSOR_PORT", "8789"))), Handler) as server:
        server.serve_forever()
