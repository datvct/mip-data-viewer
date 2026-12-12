"""Detect and reverse translucent blue marks using verified opacity patterns."""

from collections import deque
from typing import NamedTuple

import cv2
import numpy as np

from contact_overlay import remove_contact_overlay

MATCH_SIZE = 600
MIN_CORRELATION = 0.63
RECENT_PATTERNS = deque(maxlen=4)


class WatermarkStamp(NamedTuple):
    bounds: tuple[int, int, int, int]
    shape: np.ndarray
    colored_surface: bool = False
    pale_only: bool = False
    dark_only: bool = False


def border_templates(image, border_mask, *, require_light_background=False):
    """Yield opacity shapes and ink colors from separated blue border marks."""
    blue, green, red = cv2.split(image)
    contrast = blue - red
    height, width = image.shape[:2]
    unit = max(height, width) / MATCH_SIZE
    # Preserve the narrow gap between stacked marks on smaller copies.
    minimum_ink = 32 if unit < 0.5 else 16
    ink = (contrast > minimum_ink) & (blue - green > 4) & (border_mask != 0)
    kernel = np.ones((1 if unit < 0.85 else 3, 2 * max(1, round(3 * unit)) + 1), dtype=np.uint8)
    grouped = cv2.dilate(ink.astype(np.uint8), kernel)
    _, _, components, _ = cv2.connectedComponentsWithStats(grouped)

    for x, y, w, h, _ in components[1:]:
        if y >= height * 0.20 or min(w, h) < 14 or w < width * 0.045:
            continue
        if w * h > width * height * 0.06:
            continue
        bounds = np.s_[y:y + h, x:x + w]
        if require_light_background:
            # A logo on a light margin can be useful even when the edge
            # remover skipped that corner. Exclude blue hardware up there.
            patch = image[bounds]
            background = ~ink[bounds]
            if not background.any() or np.mean(patch.min(axis=2)[background] >= 235) < .80:
                continue
        shape = np.where(ink[bounds], contrast[bounds], 0)
        strong_contrast = np.percentile(shape[shape > 0], 93)
        opacity = np.clip(shape / strong_contrast, 0, 1)
        color = np.median(image[bounds][opacity >= 0.9], axis=0)
        yield opacity, color


def repeat_review_mask(original, result):
    """Find surviving enlarged copies of a corner logo using the source as evidence."""
    if original.shape != result.shape:
        return None
    height, width = original.shape[:2]
    scale = min(1, 420 / max(height, width))
    w, h = max(1, round(width * scale)), max(1, round(height * scale))
    if min(w, h) < 90:
        return None
    before, after = (
        cv2.resize(image, (w, h), interpolation=cv2.INTER_AREA).astype(np.float32)
        for image in (original, result)
    )
    corners = np.zeros((h, w), np.uint8)
    corners[:round(h * .23), :round(w * .35)] = 255
    corners[:round(h * .23), round(w * .65):] = 255
    interior = np.s_[round(h * .18):round(h * .87), round(w * .08):round(w * .92)]
    old, new = (blue_detail(image[interior]) for image in (before, after))
    mask = np.zeros((h, w), np.uint8)
    for reference, _ in border_templates(before, corners, require_light_background=True):
        if not .32 <= reference.shape[0] / reference.shape[1] <= 1.15:
            continue
        match = locate_logo_shape(old, reference, w, h)
        if match is None:
            continue
        x, y, shape = match
        ph, pw = shape.shape
        area = np.s_[y:y + ph, x:x + pw]
        previous, current = old[area], new[area]
        marked = mask[interior][area]
        for part in (
            np.s_[:, :], np.s_[:, :pw // 2], np.s_[:, pw // 2:],
            np.s_[:ph // 2, :], np.s_[ph // 2:, :],
        ):
            guide = shape[part] - shape[part].mean()
            energy = np.sum(guide**2)
            if energy < 12:
                continue
            old_signal = np.sum(guide * previous[part])
            new_signal = np.sum(guide * current[part])
            detail = current[part] - current[part].mean()
            agreement = new_signal / max(1, np.sqrt(energy * np.sum(detail**2)))
            if old_signal >= 4 * energy and new_signal >= max(1.8 * energy, .18 * old_signal) and agreement >= .20:
                marked[part][guide > .12] = 255
    return mask if mask.any() else None


def blue_detail(image):
    cast = image[:, :, 0] - image[:, :, 2]
    return cast - cv2.GaussianBlur(cast, (0, 0), 4)


def locate_logo_shape(feature, reference, image_width, image_height):
    """Confirm where an enlarged copy of the logo appears in the unedited image."""
    height, width = feature.shape
    smallest = max(round(image_width * .24), round(reference.shape[1] * 1.45))
    largest = min(round(image_width * .59), round(reference.shape[1] * 3.8))
    best, best_score = None, .32
    for target_width in range(smallest, largest + 1, max(2, round(reference.shape[1] * .025))):
        target_height = round(target_width * reference.shape[0] / reference.shape[1])
        if target_height > height or target_width > width:
            continue
        shape = cv2.resize(reference, (target_width, target_height))
        guide = shape - cv2.GaussianBlur(shape, (0, 0), 4)
        scores = cv2.matchTemplate(feature, guide, cv2.TM_CCOEFF_NORMED)
        x_centers = np.arange(scores.shape[1]) + round(image_width * .08) + target_width / 2
        y_centers = np.arange(scores.shape[0]) + round(image_height * .18) + target_height / 2
        # Outside the subject area, require a stronger match to distinguish
        # incidental text, background patterns and equipment borders.
        outer = ((abs(x_centers - image_width / 2) > .23 * image_width)[None, :]
                 | (abs(y_centers - image_height / 2) > .22 * image_height)[:, None])
        scores[outer & (scores < .48)] = 0
        _, score, _, (x, y) = cv2.minMaxLoc(scores)
        if score > best_score:
            best, best_score = (x, y, guide), score
    return best


def best_repeat(feature, templates, *, detail_sigma=None, confidence=MIN_CORRELATION, min_width=0):
    """Locate a scaled copy of a watermark template in the interior."""
    height, width = feature.shape
    best = None
    best_score = confidence
    if detail_sigma is not None:
        feature = feature - cv2.GaussianBlur(feature, (0, 0), detail_sigma)

    for opacity, color in templates:
        coarse = None
        coarse_score = 0.0
        for scales in (np.arange(0.8, 4.05, 0.08), np.arange(-0.08, 0.081, 0.02)):
            if coarse is not None:
                scales = scales + coarse
            for scale in scales:
                w = round(opacity.shape[1] * scale)
                h = round(opacity.shape[0] * scale)
                if w < min_width or w > width or h > height:
                    continue
                shape = cv2.resize(opacity, (w, h))
                pattern = shape
                if detail_sigma is not None:
                    pattern = shape - cv2.GaussianBlur(shape, (0, 0), detail_sigma)
                scores = cv2.matchTemplate(feature, pattern, cv2.TM_CCOEFF_NORMED)
                _, score, _, location = cv2.minMaxLoc(scores)
                if score > coarse_score:
                    coarse_score, coarse = score, scale
                if score > best_score:
                    best_score = score
                    best = location, shape, color, opacity
            if coarse is None:
                break
    return best


def remember_pattern(opacity, color):
    """Keep only derived patterns that matched a repeat within the same image."""
    width = 112
    height = max(1, round(opacity.shape[0] * width / opacity.shape[1]))
    pattern = cv2.resize(opacity, (width, height))
    for previous, _ in RECENT_PATTERNS:
        if abs(previous.shape[0] - height) > 8:
            continue
        comparable = cv2.resize(previous, (width, height))
        score = cv2.matchTemplate(comparable, pattern, cv2.TM_CCOEFF_NORMED)[0, 0]
        if score >= 0.8:
            return
    RECENT_PATTERNS.appendleft((pattern, color))


def find_repeat(interior, mask, templates, *, detail_sigma, from_border, min_width=0):
    """Cross-check low-contrast matches against pixels with muted colors."""
    blue, green, red = cv2.split(interior)
    contrast = blue - red
    blue_pixels = (blue >= green) & (mask == 0)
    feature = np.clip((contrast - 2) / 35, 0, 1) * blue_pixels
    match = best_repeat(feature, templates, min_width=min_width)
    if match is not None:
        return match

    detail = np.clip((contrast - 1) / 22, 0, 1) * blue_pixels
    saturation = cv2.cvtColor(interior.astype(np.uint8), cv2.COLOR_BGR2HSV)[:, :, 1]
    neutral = detail * np.clip((125 - saturation.astype(np.float32)) / 45, 0, 1)
    # A blue product panel can hide part of the mark in the unweighted map.
    # The weaker match is accepted only with the same pattern, scale and location.
    neutral_threshold = 0.40 if from_border else 0.43
    full_threshold = 0.36 if from_border else neutral_threshold
    crosscheck = best_repeat(neutral, templates, detail_sigma=detail_sigma,
                             confidence=neutral_threshold, min_width=min_width)
    if crosscheck is not None:
        match = best_repeat(detail, templates, detail_sigma=detail_sigma,
                            confidence=full_threshold, min_width=min_width)
        if match is not None and match[3] is crosscheck[3]:
            distance = sum(abs(a - b) for a, b in zip(match[0], crosscheck[0]))
            size_difference = max(abs(a - b) for a, b in zip(match[1].shape, crosscheck[1].shape))
            if distance <= max(3, max(interior.shape[:2]) // 80) and size_difference <= 4:
                return crosscheck

    return None


def find_pale_repeat(interior, mask, templates, *, min_width=0):
    """Confirm faint marks using only the part that lies on a bright surface."""
    blue, green, red = cv2.split(interior)
    contrast = blue - red
    light = (
        (interior.min(axis=2) >= 220) & (interior.max(axis=2) >= 235)
        & (blue >= green) & (mask == 0)
    )
    feature = np.clip((contrast - 1) / 16, 0, 1) * light
    match = best_repeat(feature, templates, confidence=0.32, min_width=min_width)
    if match is None:
        return None

    (x, y), shape, _, _ = match
    height, width = shape.shape
    area = np.s_[y:y + height, x:x + width]
    visible = light[area]
    values = contrast[area]
    strong_strokes = shape > 0.6
    strokes = visible & strong_strokes
    substrate = visible & (shape < 0.025)
    stroke_count = np.count_nonzero(strokes)
    if stroke_count < max(20, np.count_nonzero(strong_strokes) * 0.18):
        return None
    if np.count_nonzero(substrate) < max(20, stroke_count / 3):
        return None
    if np.median(values[strokes]) - np.median(values[substrate]) < 3:
        return None

    # Pixels under the device are excluded from the confirmation so blue
    # hardware cannot overwhelm the shape comparison on the background.
    correlation = np.corrcoef(shape[visible], values[visible])[0, 1]
    return match if correlation >= 0.60 else None


def remove_repeated_watermark(original, result, border_mask):
    """Reverse a matching mark and return its bounds and shape for the final check."""
    height, width = original.shape[:2]
    scale = min(1, MATCH_SIZE / max(height, width))
    working_width, working_height = max(1, round(width * scale)), max(1, round(height * scale))
    size = (working_width, working_height)
    working = cv2.resize(original, size, interpolation=cv2.INTER_AREA).astype(np.float32)
    if border_mask is None:
        border_mask = np.zeros((height, width), dtype=np.uint8)
    working_mask = cv2.resize(border_mask, size, interpolation=cv2.INTER_NEAREST)
    x, y = working_width // 10, working_height // 6
    area = np.s_[y:working_height * 81 // 100, x:working_width - x]
    interior = working[area]
    if min(interior.shape[:2]) < 16:
        return None

    templates = list(border_templates(working, working_mask))
    # Find reference logos independently of which corners the removal mask
    # selected. The interior still has to match the reference before editing.
    top_margin = np.zeros_like(working_mask)
    top_margin[:round(working_height * .16)] = 255
    corner_templates = list(border_templates(working, top_margin, require_light_background=True))
    sigma = max(1.5, max(size) * 7 / MATCH_SIZE)
    # Prefer a verified, enlarged repeat from the light outer margin before
    # considering small repeated labels or icons printed on the product.
    for candidates, from_border, min_width in (
        (corner_templates, True, round(interior.shape[1] * .24)),
        (templates, True, 0),
        (corner_templates, True, 0),
        (RECENT_PATTERNS, False, 0),
    ):
        if not candidates:
            continue
        match = find_repeat(
            interior, working_mask[area], candidates, detail_sigma=sigma,
            from_border=from_border, min_width=min_width,
        )
        pale_only = match is None
        if pale_only:
            match = find_pale_repeat(interior, working_mask[area], candidates, min_width=min_width)
        if match is None and from_border:
            stamp = remove_repeat_on_colored_surface(
                original, result, working, area, candidates, min_width=min_width,
            )
            if stamp is not None:
                return stamp
        if match is None:
            continue
        (offset_x, offset_y), shape, color, pattern = match
        h, w = shape.shape
        interior_height, interior_width = interior.shape[:2]
        if w < .16 * interior_width and (
            abs(offset_x + w / 2 - interior_width / 2) > .23 * interior_width
            or abs(offset_y + h / 2 - interior_height / 2) > .23 * interior_height
        ):
            # Small matches near a device edge often come from buttons or labels.
            continue
        stamp_x, stamp_y = x + offset_x, y + offset_y
        if reverse_blend(
            original, result, border_mask, working,
            stamp_x, stamp_y, shape, color, pale_only=pale_only,
        ):
            remove_contact_overlay(working, result, stamp_x, stamp_y, shape.shape)
            if from_border:
                remember_pattern(pattern, color)
            return WatermarkStamp(
                stamp_bounds(original, working, stamp_x, stamp_y, shape),
                shape, pale_only=pale_only,
            )
    stamp = remove_repeat_from_dark_detail(
        original, result, working, area, corner_templates, border_mask,
    )
    if stamp is not None:
        return stamp
    return remove_repeat_from_local_contrast(
        original, result, working, corner_templates, border_mask,
    )


def remove_repeat_from_local_contrast(original, result, working, templates, border):
    """Cross-check faint centered strokes against two scales of local blue contrast."""
    height, width = working.shape[:2]
    x, y = round(width * .24), round(height * .29)
    region = np.s_[y:height - y, x:width - x]
    cast = working[region][:, :, 0] - working[region][:, :, 2]
    unit = max(height, width) / MATCH_SIZE
    matches = []
    strengths = []
    for sigma in (7 * unit, 20 * unit):
        feature = cast - cv2.GaussianBlur(cast, (0, 0), sigma)
        match = best_repeat(cast, templates, detail_sigma=sigma, confidence=.27,
                            min_width=round(width * .275))
        if match is None:
            return None
        (left, top), shape, color, reference = match
        h, w = shape.shape
        guide = shape - cv2.GaussianBlur(shape, (0, 0), sigma)
        patch = feature[top:top + h, left:left + w]
        strengths.append(float((guide * patch).sum() / max(1, (guide**2).sum())))
        matches.append((left, top, shape, color, reference))
    left, top, shape, color, reference = matches[0]
    second_x, second_y, second_shape, _, second_reference = matches[1]
    if (reference is not second_reference or abs(left - second_x) + abs(top - second_y) > 5
            or max(abs(a - b) for a, b in zip(shape.shape, second_shape.shape)) > 5
            or min(strengths) < 8 or max(strengths) > 1.4 * min(strengths)):
        return None
    opacity = min(strengths) / max(50, color[0] - color[2])
    if not .035 <= opacity <= .22:
        return None
    bounds = stamp_bounds(original, working, x + left, y + top, shape)
    left, top, right, bottom = bounds
    destination = np.s_[top:bottom, left:right]
    alpha = cv2.resize(shape, (right - left, bottom - top)) * opacity
    alpha[border[destination] != 0] = 0
    alpha = alpha[..., None]
    pixels = result[destination]
    pixels[:] = np.clip(np.rint((pixels - alpha * color) / (1 - alpha)), 0, 255)
    return WatermarkStamp(bounds, shape, dark_only=True)


def dark_detail_match(interior, templates):
    """Find a large repeat using the visible portion on dark components."""
    blue, green, red = cv2.split(interior)
    neutral = (interior.max(axis=2) < 105) & (green <= blue + 8) & (red <= blue + 16)
    weights = cv2.erode(neutral.astype(np.uint8), np.ones((3, 3), np.uint8))
    weights = weights[::2, ::2].astype(np.float32)
    if weights.sum() < 150:
        return None
    cast = (blue - red)[::2, ::2]
    weighted_cast = weights * cast
    height, width = weights.shape
    best, best_score = None, .72
    for template, color in templates:
        if not .45 <= template.shape[0] / template.shape[1] <= .95:
            continue
        for ratio in np.arange(.36, .66, .009):
            w = round(width * ratio)
            h = round(w * template.shape[0] / template.shape[1])
            if not 4 <= h <= height:
                continue
            shape = cv2.resize(template, (w, h)).astype(np.float32)
            score, strength, energy = weighted_stamp_score(weights, weighted_cast, cast, shape)
            yy, xx = np.ogrid[:score.shape[0], :score.shape[1]]
            centered = (abs(xx + w / 2 - width / 2) <= width * .14) & (
                abs(yy + h / 2 - height / 2) <= height * .16
            )
            score[(energy < 24) | (strength < 10) | (strength > 55) | ~centered] = 0
            _, value, _, (x, y) = cv2.minMaxLoc(score)
            if value > best_score:
                best = (x * 2, y * 2), cv2.resize(shape, (2 * w, 2 * h)), color, strength[y, x]
                best_score = value
    return best


def weighted_stamp_score(weights, weighted_cast, cast, shape):
    def correlate(source, pattern):
        return cv2.matchTemplate(source, pattern, cv2.TM_CCORR)

    window = np.ones_like(shape)
    samples = np.maximum(correlate(weights, window), 1)
    cast_sum = correlate(weighted_cast, window)
    shape_sum = correlate(weights, shape)
    energy = correlate(weights, shape * shape) - shape_sum**2 / samples
    variance = correlate(weighted_cast * cast, window) - cast_sum**2 / samples
    signal = correlate(weighted_cast, shape) - cast_sum * shape_sum / samples
    score = signal / np.sqrt(np.maximum(energy * variance, 1))
    return score, signal / np.maximum(energy, 1), energy


def remove_repeat_from_dark_detail(original, result, working, area, templates, border):
    match = dark_detail_match(working[area], templates)
    if match is None:
        return None
    (x, y), shape, color, strength = match
    bounds = stamp_bounds(original, working, x + area[1].start, y + area[0].start, shape)
    left, top, right, bottom = bounds
    region = np.s_[top:bottom, left:right]
    opacity = cv2.resize(shape, (right - left, bottom - top))
    opacity *= float(np.clip(strength / max(color[0] - color[2], 50), .06, .25))
    source = original[region]
    dark = cv2.erode((source.max(axis=2) < 105).astype(np.uint8), np.ones((5, 5), np.uint8))
    protected = (dark == 0) | (border[region] != 0)
    restore_dark_stamp_surface(result[region], source, opacity, color, protected)
    return WatermarkStamp(bounds, shape, dark_only=True)


def overlay_opacity(interior, backdrop, color):
    ink = color - backdrop
    difference = interior - backdrop
    alpha = (difference * ink).sum(axis=2) / np.maximum((ink * ink).sum(axis=2), 400)
    error = np.linalg.norm(difference - alpha[..., None] * ink, axis=2)
    return np.clip(alpha, 0, .30) * np.clip(1 - error / 22, 0, 1)


def remove_repeat_on_colored_surface(original, result, working, area, templates, *, min_width=0):
    """Match a blue stamp over saturated colors using the direction of its color shift."""
    interior = working[area]
    if min(interior.shape[:2]) < 42:
        return None
    if not min_width and np.mean(np.ptp(interior, axis=2) > 100) < .12:
        return None
    source = interior.astype(np.uint8)
    backdrop = cv2.medianBlur(source, 21).astype(np.float32)
    confirmation = cv2.medianBlur(source, 15).astype(np.float32)
    for template, color in templates:
        feature = overlay_opacity(interior, backdrop, color)
        match = best_repeat(
            feature, [(template, color)], detail_sigma=5, confidence=.34, min_width=min_width,
        )
        if match is None:
            continue
        (x, y), shape, _, _ = match
        h, w = shape.shape
        height, width = interior.shape[:2]
        if abs(x + w / 2 - width / 2) > .15 * width or abs(y + h / 2 - height / 2) > .15 * height:
            continue
        patch = np.s_[y:y + h, x:x + w]
        guide = shape - cv2.GaussianBlur(shape, (0, 0), 5)
        second = overlay_opacity(interior, confirmation, color)
        second -= cv2.GaussianBlur(second, (0, 0), 5)
        if cv2.matchTemplate(second[patch], guide, cv2.TM_CCOEFF_NORMED)[0, 0] < .26:
            continue
        strong = shape > .70
        observed = feature[patch][strong] / shape[strong]
        supported = observed[observed >= .07]
        if supported.size < max(30, .12 * observed.size):
            continue
        opacity = float(np.clip(np.percentile(supported, 85), .06, .24))
        bounds = stamp_bounds(original, working, x + area[1].start, y + area[0].start, shape)
        left, top, right, bottom = bounds
        pixels = result[top:bottom, left:right]
        alpha = cv2.resize(shape, (right - left, bottom - top))[..., None] * opacity
        pixels[:] = np.clip(np.rint((pixels - alpha * color) / (1 - alpha)), 0, 255)
        return WatermarkStamp(bounds, shape, colored_surface=True)
    return None


def stamp_bounds(original, working, x, y, shape):
    height, width = original.shape[:2]
    working_height, working_width = working.shape[:2]
    h, w = shape.shape
    return (
        round(x * width / working_width), round(y * height / working_height),
        round((x + w) * width / working_width), round((y + h) * height / working_height),
    )


def has_stamp_residue(image, stamp, original=None):
    """Look for the same stroke pattern after removal, including partial traces."""
    left, top, right, bottom = stamp.bounds
    shape = stamp.shape
    height, width = shape.shape
    patch = cv2.resize(image[top:bottom, left:right], (width, height), interpolation=cv2.INTER_AREA)
    blue, _, red = cv2.split(patch.astype(np.float32))
    neutral = np.ptp(patch, axis=2) < 65
    sigma = max(1.5, height / 15)
    cast = blue - red
    light = cv2.cvtColor(patch, cv2.COLOR_BGR2GRAY)
    color_detail = cast - cv2.GaussianBlur(cast, (0, 0), sigma)
    light_detail = light - cv2.GaussianBlur(light, (0, 0), sigma)
    original_detail = None
    if original is not None:
        source = cv2.resize(original[top:bottom, left:right], (width, height), interpolation=cv2.INTER_AREA)
        source_cast = source[:, :, 0].astype(np.float32) - source[:, :, 2]
        original_detail = source_cast - cv2.GaussianBlur(source_cast, (0, 0), sigma)
    strokes = shape - cv2.GaussianBlur(shape, (0, 0), sigma)
    if original_detail is not None:
        # On tinted metal the white background can hide the residual signal.
        # Require the same chroma pattern in the original device surface.
        metal = (patch.max(axis=2) < 220) & (np.ptp(patch, axis=2) < 105)
        if np.count_nonzero(metal & (shape > .55)) >= 35:
            guide = strokes[metal]
            guide -= guide.mean()
            energy = np.dot(guide, guide)
            source_trace = original_detail[metal]
            source_trace -= source_trace.mean()
            remaining_trace = color_detail[metal]
            remaining_trace -= remaining_trace.mean()
            source_score = np.dot(guide, source_trace)
            remaining_score = np.dot(guide, remaining_trace)
            if (source_score > .35 * np.sqrt(energy * np.dot(source_trace, source_trace))
                    and remaining_score > max(4 * energy, .15 * source_score)
                    and remaining_score > .18 * np.sqrt(energy * np.dot(remaining_trace, remaining_trace))):
                return True
    areas = (
        np.s_[:, :], np.s_[:, :width // 2], np.s_[:, width // 2:],
        np.s_[:height // 2, :], np.s_[height // 2:, :],
    )
    for area in areas:
        # Low-saturation surfaces make a faint blue imprint easier to confirm.
        visible = neutral[area]
        if np.count_nonzero(visible & (shape[area] > .55)) < 35:
            continue
        guide = strokes[area][visible]
        guide = guide - guide.mean()
        energy = np.dot(guide, guide)
        if original_detail is not None:
            source_trace = original_detail[area][visible]
            remaining_trace = color_detail[area][visible]
            source_trace -= source_trace.mean()
            remaining_trace -= remaining_trace.mean()
            source_agreement = np.dot(guide, source_trace)
            remaining_agreement = np.dot(guide, remaining_trace)
            # Require a confirmed match in the input before accepting a weaker
            # residual signal. This avoids treating a blue surface as a logo.
            if (source_agreement > 4 * energy
                    and source_agreement > 0.28 * np.sqrt(energy * np.dot(source_trace, source_trace))
                    and remaining_agreement > max(1.25 * energy, 0.08 * source_agreement)
                    and remaining_agreement > 0.21 * np.sqrt(energy * np.dot(remaining_trace, remaining_trace))):
                return True
        for detail, minimum, correlation in ((color_detail, 3, .16), (light_detail, 4, .24)):
            residue = detail[area][visible]
            residue = residue - residue.mean()
            agreement = np.dot(guide, residue)
            # Inpainting can leave a light or dark outline of the original stamp.
            if detail is light_detail:
                agreement = abs(agreement)
            if agreement > minimum * energy and agreement > correlation * np.sqrt(
                energy * np.dot(residue, residue)
            ):
                return True
    return False


def stamp_blue_trace(image, original, stamp):
    """Measure signed blue detail aligned with a stamp on neutral device surfaces."""
    left, top, right, bottom = stamp.bounds
    area = np.s_[top:bottom, left:right]
    height, width = stamp.shape.shape
    source = cv2.resize(original[area], (width, height), interpolation=cv2.INTER_AREA)
    visible = (source.max(axis=2) < 225) & (np.ptp(source, axis=2) < 90)
    if np.count_nonzero(visible & (stamp.shape > .55)) < 35:
        return 0.0
    sigma = max(1.5, height / 15)
    guide = (stamp.shape - cv2.GaussianBlur(stamp.shape, (0, 0), sigma))[visible]
    guide -= guide.mean()
    patch = cv2.resize(image[area], (width, height), interpolation=cv2.INTER_AREA)
    cast = patch[:, :, 0].astype(np.float32) - patch[:, :, 2]
    trace = (cast - cv2.GaussianBlur(cast, (0, 0), sigma))[visible]
    return max(0.0, float(np.dot(guide, trace) / max(np.dot(guide, guide), .001)))


def reverse_blend(original, result, border_mask, working, x, y, shape, color, *, pale_only=False):
    h, w = shape.shape
    source = working[y:y + h, x:x + w]
    strong = shape > 0.7
    if not strong.any():
        return False
    contrast = source[:, :, 0] - source[:, :, 2]
    estimated = np.median(contrast[strong] / ((color[0] - color[2]) * shape[strong]))
    background_alpha = (255 - source) / np.maximum(255 - color, 1)
    white_samples = (
        strong & (source.min(axis=2) > 190) & (source.max(axis=2) >= 235)
        & (np.ptp(background_alpha, axis=2) < 0.05)
    )
    white_opacity = background_alpha[:, :, 2][white_samples] / shape[white_samples]
    strong_count = np.count_nonzero(strong)
    if white_opacity.size >= max(20, strong_count // 60):
        estimated = np.median(white_opacity)
    elif estimated > 0.32 and white_opacity.size >= max(30, strong_count // 100):
        # A blue-toned product can inflate the estimate. Use a smaller white sample
        # only when its estimates agree and the corrected opacity is plausible.
        lower, median, upper = np.percentile(white_opacity, (20, 50, 80))
        if upper - lower <= 0.08:
            estimated = median
    if not 0.025 <= estimated <= 0.32:
        return False

    left, top, right, bottom = stamp_bounds(original, working, x, y, shape)
    area = np.s_[top:bottom, left:right]
    opacity = cv2.resize(shape, (right - left, bottom - top)) * estimated
    pixels = result[area]
    contrast = pixels[:, :, 0].astype(np.float32) - pixels[:, :, 2]
    saturation = np.ptp(pixels.astype(np.float32), axis=2)
    stroke = (opacity >= 0.01) & (border_mask[area] == 0)
    if pale_only:
        stroke &= saturation <= 55
    if not stroke.any():
        return False
    # Estimate the nearby color cast from outside the matched watermark. Use it
    # to adjust attenuation over both white backgrounds and gray device panels.
    baseline = cv2.inpaint(contrast, stroke.astype(np.uint8), 3, cv2.INPAINT_TELEA)
    contrast_gap = color[0] - color[2] - baseline
    local_alpha = np.clip((contrast - baseline) / np.maximum(contrast_gap, 40), 0, 0.32)
    local_alpha = np.minimum(local_alpha, opacity * 1.5)
    weight = np.clip((80 - saturation) / 90, 0, 0.65)
    alpha = (opacity[stroke] + weight[stroke] * (local_alpha[stroke] - opacity[stroke]))[:, None]
    pixels[stroke] = np.clip(
        np.rint((pixels[stroke] - alpha * color) / (1 - alpha)), 0, 255
    ).astype(np.uint8)
    if not pale_only:
        restore_dark_stamp_surface(pixels, original[area], opacity, color, border_mask[area])
    remove_pale_fringe(pixels, original[area], stroke)
    restore_flat_stamp_surface(result, original, border_mask, (left, top, right, bottom), opacity, color)
    return True


def interpolate_flat_surface(source, support):
    """Estimate the underlying color from opposing sides of each stroke."""
    height, width = support.shape
    span_limit = max(12, round(min(height, width) * .5))
    best = np.full(support.shape, np.inf, dtype=np.float32)
    background = np.zeros_like(source)
    for axis, length in enumerate((height, width)):
        positions = np.broadcast_to(
            np.arange(length).reshape((-1, 1) if axis == 0 else (1, -1)), support.shape,
        )
        before = np.maximum.accumulate(np.where(support, -1, positions), axis=axis)
        after = np.flip(np.minimum.accumulate(
            np.flip(np.where(support, length, positions), axis=axis), axis=axis,
        ), axis=axis)
        span = after - before
        left = np.take_along_axis(source, np.maximum(before, 0)[..., None], axis=axis)
        right = np.take_along_axis(source, np.minimum(after, length - 1)[..., None], axis=axis)
        difference = np.max(np.abs(right - left), axis=2)
        score = difference + .15 * span
        accept = support & (before >= 0) & (after < length) & (span <= span_limit)
        accept &= (difference <= 12) & (score < best)
        weight = (positions - before) / np.maximum(span, 1)
        background[accept] = (left + (right - left) * weight[..., None])[accept]
        best[accept] = score[accept]
    return background, np.isfinite(best)


def restore_flat_stamp_surface(result, original, border, bounds, opacity, color):
    """Clear low-contrast stamp outlines on flat panels without redrawing details."""
    left, top, right, bottom = bounds
    height, width = original.shape[:2]
    pad = max(8, round(min(opacity.shape) * .08))
    above, below = min(top, pad), min(height - bottom, pad)
    before, after = min(left, pad), min(width - right, pad)
    area = np.s_[top - above:bottom + below, left - before:right + after]
    opacity = np.pad(opacity, ((above, below), (before, after)))
    diameter = 2 * max(2, round(min(opacity.shape) / 60)) + 1
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (diameter, diameter))
    support = cv2.dilate((opacity >= .006).astype(np.uint8), kernel) != 0
    source = original[area].astype(np.float32)
    background, flat = interpolate_flat_surface(source, support)
    ink = color - background
    difference = source - background
    alpha = (ink * difference).sum(axis=2) / np.maximum((ink * ink).sum(axis=2), 400)
    error = np.max(np.abs(difference - alpha[..., None] * ink), axis=2)
    light_panel = (background.min(axis=2) >= 145) & (np.ptp(background, axis=2) <= 65)
    near_opacity = cv2.dilate(opacity, kernel)
    patch = result[area]
    watermark = (error <= 8) & (alpha >= .012) & (alpha <= 1.6 * near_opacity + .025)
    # A mismatched stroke can brighten a pixel that had no visible ink.
    halo = (np.max(np.abs(difference), axis=2) <= 8) & (
        np.max(np.abs(patch - background), axis=2) >= 3
    )
    repair = flat & light_panel & (border[area] == 0) & (watermark | halo)
    patch[repair] = np.rint(background[repair]).astype(np.uint8)


def restore_dark_stamp_surface(result, original, opacity, color, border):
    """Use local chroma to undo the stamp on dark, nearly neutral surfaces."""
    source = original.astype(np.float32)
    support = cv2.dilate((opacity >= .007).astype(np.uint8), np.ones((5, 5), np.uint8))
    cast = source[:, :, 0] - source[:, :, 2]
    baseline = cv2.inpaint(cast, support, 4, cv2.INPAINT_NS)
    ink_gap = color[0] - color[2] - baseline
    alpha = np.clip((cast - baseline) / np.maximum(ink_gap, 40), 0, .32)
    reconstructed = (source - alpha[:, :, None] * color) / (1 - alpha[:, :, None])
    dark = np.clip((108 - reconstructed.max(axis=2)) / 37, 0, 1)
    neutral = np.clip((14 - np.ptp(reconstructed, axis=2)) / 8, 0, 1)
    weight = support * dark * neutral * (border == 0)
    if not np.any(weight):
        return
    weight = weight[:, :, None]
    result[:] = np.clip(np.rint(result * (1 - weight) + reconstructed * weight), 0, 255).astype(np.uint8)

    # A chroma correction can leave a gray outline on matte plastic. Rebuild
    # only low-detail pixels along the confirmed strokes and keep device edges.
    luminance = cv2.cvtColor(result, cv2.COLOR_BGR2GRAY)
    kernel = np.ones((5, 5), np.uint8)
    local_range = cv2.dilate(luminance, kernel) - cv2.erode(luminance, kernel)
    detail = cv2.dilate(local_range, kernel)
    flat = np.clip((14 - detail.astype(np.float32)) / 8, 0, 1) * weight[:, :, 0]
    backdrop = cv2.inpaint(luminance, support, 4, cv2.INPAINT_NS)
    adjustment = (backdrop.astype(np.float32) - luminance) * flat
    result[:] = np.clip(np.rint(result + adjustment[:, :, None]), 0, 255).astype(np.uint8)

    # Reduce faint JPEG outlines inside the matched strokes on matte plastic.
    # Preserve relief lettering by excluding sharp edges and deep shadows.
    smooth = cv2.bilateralFilter(result, 17, 15, 6)
    matte = (support != 0) & (border == 0) & (local_range < 14)
    matte &= (luminance > 20) & (luminance < 95) & (np.ptp(result, axis=2) < 16)
    result[matte] = smooth[matte]


def remove_pale_fringe(pixels, original, stroke):
    """Neutralize pale cyan at the matched edge while retaining saturated colors."""
    diameter = max(7, min(pixels.shape[:2]) // 16 * 2 + 1)
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (diameter, diameter))
    nearby = cv2.dilate(stroke.astype(np.uint8), kernel) != 0

    def pale_cyan(image):
        hue, saturation, brightness = cv2.split(cv2.cvtColor(image, cv2.COLOR_BGR2HSV))
        minimum_saturation = np.where(stroke, 3, 7)
        return (
            (hue >= 87) & (hue <= 112) & (saturation >= minimum_saturation)
            & (saturation <= 54) & (brightness >= 208)
        )

    pale_mark = nearby & (pale_cyan(original) | pale_cyan(pixels))
    if not pale_mark.any():
        return

    # Light, low-saturation patches have enough surrounding context to rebuild
    # the background under the watermark. Keep saturated lamp pixels intact.
    fringe = cv2.dilate(pale_mark.astype(np.uint8), np.ones((3, 3), dtype=np.uint8)) != 0
    light_surface = (original.min(axis=2) >= 166) & (original.max(axis=2) >= 206)
    light_surface &= (
        original.max(axis=2).astype(np.int16) - original.min(axis=2) <= 50
    )
    repair = fringe & light_surface & nearby
    if not repair.any():
        return

    # Sample nearby light pixels with similar lightness, excluding the watermark
    # and saturated pixels that belong to the lamp or the product label.
    reference = light_surface & ~fringe
    guide = pixels.astype(np.float32)
    guide_level = guide.max(axis=2)
    source_level = original.max(axis=2).astype(np.float32)
    totals = np.zeros_like(guide)
    weights = np.zeros_like(guide_level)
    for level in range(205, 261, 10):
        sample_weight = np.maximum(0, 1 - np.abs(source_level - level) / 16) * reference
        weight = cv2.GaussianBlur(sample_weight.astype(np.float32), (0, 0), 4)
        colors = cv2.GaussianBlur(original * sample_weight[:, :, None], (0, 0), 4)
        target = np.maximum(0, 1 - np.abs(guide_level - level) / 16)
        totals += colors * target[:, :, None]
        weights += weight * target
    clean = repair & (weights > 0.10)
    pixels[clean] = np.clip(np.rint(totals[clean] / weights[clean, None]), 0, 255).astype(np.uint8)
