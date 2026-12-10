"""Detect repeated light lettering and dark text that spans a photo and its background."""

import cv2
import numpy as np


def text_watermark_mask(image):
    """Return the detected text strokes in the original image coordinates."""
    height, width = image.shape[:2]
    if min(height, width) < 90:
        return None
    scale = min(1, 640 / max(height, width))
    working = image if scale == 1 else cv2.resize(
        image, (round(width * scale), round(height * scale)), interpolation=cv2.INTER_AREA,
    )
    mask = repeated_light_text(working)
    if mask is None:
        mask = dark_overlay_text(working)
    if mask is None or scale == 1:
        return mask
    return cv2.resize(mask, (width, height), interpolation=cv2.INTER_NEAREST)


def autocorrelation(feature):
    """Compare the bright-stroke pattern to its translations without wrapping."""
    height, width = feature.shape
    shape = (2 * height - 1, 2 * width - 1)
    centered = feature - feature.mean()
    power = np.fft.rfft2(centered, s=shape, axes=(0, 1))
    correlation = np.fft.fftshift(np.fft.irfft2(abs(power) ** 2, s=shape, axes=(0, 1)))
    x = np.arange(1 - width, width)[None, :]
    y = np.arange(1 - height, height)[:, None]
    return correlation / ((height - abs(y)) * (width - abs(x))) / np.mean(centered ** 2), x, y


def peak(correlation, region):
    index = np.argmax(np.where(region, correlation, -np.inf))
    row, column = np.unravel_index(index, correlation.shape)
    return row, column, correlation[row, column] if region[row, column] else -np.inf


def light_text_periods(correlation, x, y, height, width):
    """Require both a diagonal offset and a recurring row spacing."""
    across = (x >= width * .23) & (x <= width * .70) & (y <= -.08 * x) & (y >= -.65 * x)
    row, column, score = peak(correlation, across)
    if score < .17:
        return
    horizontal = int(x[0, column]), int(y[row, 0])
    vertical_region = (abs(x) < width * .10) & (y >= height * .08) & (y <= height * .24)
    for _ in range(3):
        row, column, score = peak(correlation, vertical_region)
        if score < .17:
            break
        dx, dy = int(x[0, column]), int(y[row, 0])
        vertical_region &= (abs(x - dx) > 3) | (abs(y - dy) > 3)
        second_row = (abs(x - 2 * dx) <= 4) & (abs(y - 2 * dy) <= 4)
        if peak(correlation, second_row)[2] >= .11:
            yield (dx, dy), horizontal


def repeat_offsets(correlation, x, y, vertical, horizontal, height, width):
    """Refine each repeat independently to tolerate slight shifts between rows."""
    offsets = {(0, 0)}
    for row in range(-int(height * .85 / vertical[1]), int(height * .85 / vertical[1]) + 1):
        for column in (-1, 0, 1):
            if row == column == 0:
                continue
            dx = row * vertical[0] + column * horizontal[0]
            dy = row * vertical[1] + column * horizontal[1]
            tolerance = max(2, abs(row))
            region = (
                (abs(x - dx) <= tolerance) & (abs(y - dy) <= tolerance)
                & (abs(x) <= width * .72) & (abs(y) <= height * .85)
            )
            iy, ix, score = peak(correlation, region)
            if score >= .12:
                offsets.add((int(x[0, ix]), int(y[iy, 0])))
    return sorted(offsets)


def repeat_support(feature, weight, offsets):
    height, width = feature.shape
    total = np.zeros_like(feature)
    weights = np.zeros_like(feature)
    votes = np.zeros(feature.shape, dtype=np.uint8)
    for dx, dy in offsets:
        translation = np.float32([[1, 0, -dx], [0, 1, -dy]])
        shifted = cv2.warpAffine(feature, translation, (width, height))
        confidence = cv2.warpAffine(weight, translation, (width, height))
        total += shifted * confidence
        weights += confidence
        votes += (shifted > .105) & (confidence > .30)
    return (votes >= 3) & (total > .075 * weights)


def repeated_light_text(image):
    """Use repeated thin bright strokes on different background regions as evidence."""
    light = image.min(axis=2).astype(np.float32)
    height, width = light.shape
    kernel_size = 2 * max(2, round(min(height, width) / 100)) + 1
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (kernel_size, kernel_size))
    background = cv2.morphologyEx(light, cv2.MORPH_OPEN, kernel)
    feature = np.clip((light - background) / np.maximum(255 - background, 16), 0, .4)
    if feature.std() < .018:
        return None
    correlation, x, y = autocorrelation(feature)
    periods = list(light_text_periods(correlation, x, y, height, width))
    if not periods:
        return None

    gradient = cv2.magnitude(cv2.Sobel(background, -1, 1, 0), cv2.Sobel(background, -1, 0, 1)) / 8
    size = 2 * max(4, round(min(height, width) / 56)) + 1
    weight = np.exp(-cv2.blur(gradient, (size, size)) / 8)
    matches = np.zeros(light.shape, dtype=bool)
    for vertical, horizontal in periods:
        offsets = repeat_offsets(correlation, x, y, vertical, horizontal, height, width)
        matches |= repeat_support(feature, weight, offsets)
    strokes = (matches & (feature > .065)).astype(np.uint8) * 255
    count = np.count_nonzero(strokes)
    if not .012 <= count / strokes.size <= .18:
        return None
    # Regular patterns confined to the device can be printed labels or terminals.
    edge_rows, edge_columns = height // 5, width // 5
    outside_rows = np.count_nonzero(strokes[:edge_rows]) + np.count_nonzero(strokes[-edge_rows:])
    outside_columns = np.count_nonzero(strokes[:, :edge_columns]) + np.count_nonzero(strokes[:, -edge_columns:])
    if min(outside_rows, outside_columns) < .08 * count:
        return None
    radius = max(1, round(min(height, width) / 220))
    return cv2.dilate(strokes, cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (2 * radius + 1,) * 2))


def tiled_light_pattern(image):
    """Return the observed opacity and predicted coverage of repeated pale text."""
    height, width = image.shape[:2]
    if min(height, width) < 150:
        return None
    scale = min(1, 640 / max(height, width))
    working = cv2.resize(image, (round(width * scale), round(height * scale)), interpolation=cv2.INTER_AREA)
    light = working.min(axis=2).astype(np.float32)
    h, w = light.shape
    radius = max(1, round(min(h, w) / 150))
    smooth = cv2.GaussianBlur(light, (0, 0), radius)
    local = np.ones((2 * radius + 3,) * 2, dtype=np.uint8)
    contrast = cv2.dilate(light, local) - cv2.erode(light, local)
    weight = np.exp(-np.maximum(contrast - 18, 0) / 15)
    feature = np.clip(light - smooth, 0, 14) * weight
    if feature.std() < .65:
        return None

    correlation, x, y = autocorrelation(feature)
    pitch_x = axis_pitch(correlation, x, y, w, along_x=True)
    pitch_y = axis_pitch(correlation, y, x, h, along_x=False)
    if pitch_x is None or pitch_y is None:
        return None
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (2 * radius + 1,) * 2)
    lift = light - cv2.morphologyEx(light, cv2.MORPH_OPEN, kernel)
    measured = np.clip(lift / np.maximum(255 - light, 25), 0, .35)
    predicted = tiled_stroke_opacity(measured, weight, pitch_x, pitch_y)
    if predicted is None:
        return None
    opacity = np.minimum(measured, predicted)
    if (w, h) != (width, height):
        opacity = cv2.resize(opacity, (width, height), interpolation=cv2.INTER_LINEAR)
        predicted = cv2.resize(predicted, (width, height), interpolation=cv2.INTER_LINEAR)
    return opacity, predicted


def axis_pitch(correlation, axis, cross_axis, length, *, along_x):
    """Refine the fundamental spacing using several corroborating harmonics."""
    minimum, maximum = (.08, .28) if along_x else (.04, .20)
    region = (axis >= minimum * length) & (axis <= maximum * length) & (abs(cross_axis) <= 3)
    row, col, score = peak(correlation, region)
    if score < .14:
        return None
    fundamental = float(axis[0, col] if along_x else axis[row, 0])
    candidates = []
    for factor in (2, 3, 4):
        if factor * fundamental > .60 * length:
            break
        region = (abs(axis - factor * fundamental) <= 3) & (abs(cross_axis) <= 3)
        row, col, score = peak(correlation, region)
        if score < .09:
            continue
        values = correlation[row, col - 1:col + 2] if along_x else correlation[row - 1:row + 2, col]
        previous, center, following = values
        curvature = previous + following - 2 * center
        adjustment = np.clip(.5 * (previous - following) / curvature, -.5, .5) if curvature < 0 else 0
        position = axis[0, col] if along_x else axis[row, 0]
        candidates.append((position + adjustment) / factor)
    return float(np.median(candidates)) if len(candidates) >= 2 else None


def tiled_stroke_opacity(measured, weight, pitch_x, pitch_y):
    """Keep strokes supported by several separated copies of the same tile."""
    height, width = measured.shape
    tile_w, tile_h = round(pitch_x), round(pitch_y)
    yy, xx = np.indices((tile_h, tile_w), dtype=np.float32)
    xx *= pitch_x / tile_w
    yy *= pitch_y / tile_h
    samples, confidence = [], []
    for row in range(int(height / pitch_y)):
        for column in range(int(width / pitch_x)):
            mx, my = xx + column * pitch_x, yy + row * pitch_y
            samples.append(cv2.remap(measured, mx, my, cv2.INTER_LINEAR))
            confidence.append(cv2.remap(weight, mx, my, cv2.INTER_LINEAR) > .72)
    values, valid = np.stack(samples), np.stack(confidence)
    votes = ((values > .016) & valid).sum(axis=0)
    counts = valid.sum(axis=0)
    supported = (counts >= 5) & (votes > .56 * counts)
    if not .025 <= supported.mean() <= .25:
        return None
    tile = np.zeros((tile_h, tile_w), dtype=np.float32)
    tile[supported] = np.nanmedian(np.where(valid[:, supported], values[:, supported], np.nan), axis=0)
    tile[tile < .014] = 0
    # Cover antialiasing as well as the stroke core, with a softer opacity at the edge.
    fringe = cv2.dilate(tile, cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (3, 3)))
    tile = np.maximum(tile * 1.55, fringe * .55)
    yy, xx = np.indices((height, width), dtype=np.float32)
    return cv2.remap(tile, (xx * tile_w / pitch_x) % tile_w, (yy * tile_h / pitch_y) % tile_h,
                     cv2.INTER_LINEAR, borderMode=cv2.BORDER_WRAP)


def undo_light_overlay(image, opacity, predicted):
    """Correct flat areas and retain existing edges and labels elsewhere."""
    result = undo_white_overlay(image, opacity)
    flat, radius = flat_areas(image, 24)
    mask = ((predicted >= .013) & (flat != 0)).astype(np.uint8) * 255
    if mask.any():
        smoothed = cv2.inpaint(image, mask, radius, cv2.INPAINT_NS)
        result[mask != 0] = smoothed[mask != 0]
    return result


def undo_white_overlay(image, opacity):
    alpha = opacity[..., None]
    return np.clip(np.rint((image - 255 * alpha) / (1 - alpha)), 0, 255).astype(np.uint8)


def flat_areas(image, threshold):
    light = image.min(axis=2)
    radius = max(2, round(min(light.shape) / 150))
    neighborhood = np.ones((2 * radius + 1,) * 2, dtype=np.uint8)
    contrast = cv2.dilate(light, neighborhood) - cv2.erode(light, neighborhood)
    flat = cv2.erode((contrast < threshold).astype(np.uint8), np.ones((3, 3), dtype=np.uint8))
    return flat, radius


def tiled_light_residue(image, opacity, predicted):
    """Look for the original strokes even when too few survive to redetect the grid."""
    height, width = image.shape[:2]
    scale = min(1, 640 / max(height, width))
    size = (round(width * scale), round(height * scale))
    light = cv2.resize(image.min(axis=2), size, interpolation=cv2.INTER_AREA)
    opacity = cv2.resize(opacity, size, interpolation=cv2.INTER_AREA)
    predicted = cv2.resize(predicted, size, interpolation=cv2.INTER_AREA)
    radius = max(2, round(min(light.shape) / 150))
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (2 * radius + 1,) * 2)
    bright = cv2.morphologyEx(light, cv2.MORPH_TOPHAT, kernel) >= 2
    original_strokes = (opacity >= .015) & (predicted >= .024)
    outside = predicted < .003
    window = (max(17, round(min(light.shape) * .082)) | 1,) * 2
    matching = stroke_density(bright, original_strokes, window)
    background = stroke_density(bright, outside, window)
    residual = bright & original_strokes & (matching > background + .16) & (matching > .18)
    return cv2.resize(residual.astype(np.uint8) * 255, (width, height), interpolation=cv2.INTER_NEAREST)


def stroke_density(strokes, region, window):
    detected = cv2.blur((strokes & region).astype(np.float32), window)
    available = cv2.blur(region.astype(np.float32), window)
    return detected / (available + .001)


def retry_tiled_light_residue(image, opacity, predicted):
    result = image
    residual = tiled_light_residue(result, opacity, predicted)
    for threshold in (19, 24):
        if not residual.any():
            break
        # Measure surface contrast on the input so the first pass cannot turn
        # an equipment edge into an eligible surface for the second pass.
        flat, radius = flat_areas(image, threshold)
        nearby = cv2.dilate(residual, np.ones((3, 3), dtype=np.uint8))
        strokes = (nearby != 0) & (predicted > .008) & (flat != 0)
        if not strokes.any():
            continue
        candidate = cv2.inpaint(result, strokes.astype(np.uint8) * 255, radius, cv2.INPAINT_NS)
        after = tiled_light_residue(candidate, opacity, predicted)
        if np.count_nonzero(after) < np.count_nonzero(residual):
            result, residual = candidate, after
    if residual.any():
        candidate = attenuate_tiled_light_residue(result, image, predicted, residual)
        after = tiled_light_residue(candidate, opacity, predicted)
        if np.count_nonzero(after) < np.count_nonzero(residual):
            result, residual = candidate, after
    return result, residual


def attenuate_tiled_light_residue(result, original, predicted, residual):
    """Reverse the remaining white overlay only where the repeated strokes agree."""
    flat, radius = flat_areas(original, 42)
    kernel = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (2 * radius + 1,) * 2)
    light = result.min(axis=2).astype(np.float32)
    backdrop = cv2.morphologyEx(light, cv2.MORPH_OPEN, kernel)
    observed = (light - backdrop) / np.maximum(255 - backdrop, 20)
    nearby = cv2.dilate(residual, np.ones((3, 3), dtype=np.uint8)) != 0
    strokes = nearby & (predicted > .012) & (flat != 0)
    return undo_white_overlay(result, np.where(strokes, np.minimum(observed, predicted), 0))


def dark_glyphs(stats, height):
    for index, (x, y, width, glyph_height, area) in enumerate(stats[1:], 1):
        if (
            height * .17 <= y and y + glyph_height <= height * .82
            and max(5, height * .023) <= glyph_height <= height * .16
            and .13 * glyph_height <= width <= 1.3 * glyph_height
            and .16 <= area / (width * glyph_height) <= .92
        ):
            yield index, int(x), int(y), int(width), int(glyph_height), int(area)


def dark_text_rows(glyphs):
    """Group similarly sized, closely spaced glyphs by baseline."""
    baselines = {(y + height, height) for _, _, y, _, height, _ in glyphs}
    for baseline, height in sorted(baselines):
        group = []
        for glyph in glyphs:
            _, x, y, _, glyph_height, _ = glyph
            if abs(y + glyph_height - baseline) > max(2, height * .14):
                continue
            if not .68 * height <= glyph_height <= 1.47 * height:
                continue
            if group and x - (group[-1][1] + group[-1][3]) > height * .75:
                if len(group) >= 5:
                    yield group
                group = []
            group.append(glyph)
        if len(group) >= 5:
            yield group


def spans_different_backgrounds(row, brightness):
    """Keep lines with dark ink on both the light backdrop and the subject."""
    height, width = brightness.shape
    if row[-1][1] + row[-1][3] - row[0][1] < width * .20:
        return False
    surroundings = []
    for _, x, y, w, h, _ in row:
        pad = max(1, round(h * .18))
        patch = brightness[max(0, y - pad):min(y + h + pad, height),
                           max(0, x - pad):min(x + w + pad, width)]
        pixels = patch[patch >= 90]
        if pixels.size < patch.size * .2:
            return False
        surroundings.append(np.median(pixels))
    return min(surroundings) >= 105 and max(surroundings) >= 233 and np.ptp(surroundings) >= 36


def add_centered_subtitle(mask, brightness, glyphs, row, glyph_height):
    left, right = row[0][1], max(x + w for _, x, _, w, _, _ in row)
    bottom = max(y + h for _, _, y, _, h, _ in row)
    below = [
        (x, y, w, h) for _, x, y, w, h, area in glyphs
        if left < x < right and bottom <= y <= bottom + glyph_height * .65
        and .66 * glyph_height <= h <= 1.48 * glyph_height and area < .33 * w * h
    ]
    for _, y, _, h in below:
        baseline = y + h
        line = [glyph for glyph in below if abs(glyph[1] + glyph[3] - baseline) <= 2]
        if len(line) < 2:
            continue
        start = min(glyph[0] for glyph in line)
        end = max(glyph[0] + glyph[2] for glyph in line)
        end = max(end, min(right, left + right - start))
        region = np.s_[min(glyph[1] for glyph in line):baseline, start:end]
        mask[region] |= (brightness[region] < 145).astype(np.uint8) * 255
        return


def dark_overlay_text(image):
    brightness = image.max(axis=2)
    ink = (brightness < 75) & (np.ptp(image, axis=2) < 36)
    _, labels, stats, _ = cv2.connectedComponentsWithStats(ink.astype(np.uint8))
    glyphs = sorted(dark_glyphs(stats, image.shape[0]), key=lambda glyph: glyph[1])
    if not 5 <= len(glyphs) <= 500:
        return None
    row = max(
        (row for row in dark_text_rows(glyphs) if spans_different_backgrounds(row, brightness)),
        key=len, default=None,
    )
    if row is None:
        return None
    mask = np.isin(labels, [glyph[0] for glyph in row]).astype(np.uint8) * 255
    glyph_height = np.median([glyph[4] for glyph in row])
    add_centered_subtitle(mask, brightness, glyphs, row, glyph_height)
    radius = max(1, round(glyph_height / 12))
    return cv2.dilate(mask, cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (2 * radius + 1,) * 2))
