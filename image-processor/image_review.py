"""Compare the delivered image with its source using OCR and image structure."""

import csv
import io
import os
import re
import subprocess
from typing import NamedTuple

import cv2
import numpy as np

DOMAIN = re.compile(r"(?:https?://|www\.|[a-z0-9-]+\.(?:com|vn|net|org)\b)", re.I)
MAX_SIDE = 1200


class Word(NamedTuple):
    text: str
    confidence: float
    box: tuple


def read_words(image):
    """Read words and their positions with local Tesseract. None means OCR failed."""
    ok, png = cv2.imencode(".png", image)
    if not ok:
        return None
    try:
        response = subprocess.run(
            ["tesseract", "stdin", "stdout", "--psm", "11", "tsv"],
            input=png.tobytes(), capture_output=True, timeout=12, check=True,
            env={**os.environ, "OMP_THREAD_LIMIT": "1"},
        )
        return [
            Word(row["text"].strip(), float(row["conf"]),
                 tuple(int(row[key]) for key in ("left", "top", "width", "height")))
            for row in csv.DictReader(io.StringIO(response.stdout.decode()), delimiter="\t")
            if row["text"] and row["text"].strip() and float(row["conf"]) >= 35
        ]
    except (OSError, subprocess.SubprocessError, ValueError, KeyError, TypeError):
        return None


def bounds(box):
    x, y, w, h = box
    return np.s_[y:y + h, x:x + w]


def in_mark(box, mask):
    patch = mask[bounds(box)]
    return patch.size and np.mean(patch != 0) >= .20


def nearby(first, second):
    x, y, w, h = first
    a, b, c, d = second
    return abs(x + w / 2 - a - c / 2) <= max(w, c) and abs(y + h / 2 - b - d / 2) <= max(h, d)


def label_key(text):
    return re.sub(r"[^A-Z0-9]", "", text.upper())


def check_text(original, result, marks, review):
    """Flag visible URLs and credible product text lost within a changed region."""
    before = read_words(original)
    after = before if np.array_equal(original, result) else read_words(result)
    if after is not None:
        for word in after:
            if DOMAIN.search(word.text):
                review[bounds(word.box)] = 255
    if before is None or after is None:
        return False
    for word in before:
        key = label_key(word.text)
        if word.confidence < 78 or len(key) < 3 or DOMAIN.search(word.text) or in_mark(word.box, marks):
            continue
        area = bounds(word.box)
        delta = cv2.absdiff(original[area], result[area])
        if not delta.size or np.mean(delta.max(axis=2) >= 20) < .12:
            continue
        if not any(key == label_key(other.text) and nearby(word.box, other.box) for other in after):
            review[area] = 255
    return True


def check_faint_text(result, review):
    """Search the full result again with faint text separated from its background."""
    height, width = result.shape[:2]
    scale = min(1, MAX_SIDE / max(height, width))
    size = max(1, round(width * scale)), max(1, round(height * scale))
    image = cv2.resize(result, size, interpolation=cv2.INTER_AREA)
    gray = cv2.cvtColor(image, cv2.COLOR_BGR2GRAY).astype(np.float32)
    blur = max(2.0, max(size) / 105)
    background = cv2.GaussianBlur(gray, (0, 0), blur)
    luminance_ink = np.where(background < 115, gray - background, background - gray)
    blue_tint = image[:, :, 0].astype(np.float32) - image[:, :, 2]
    color_ink = blue_tint - cv2.GaussianBlur(blue_tint, (0, 0), blur)
    ink = np.maximum(luminance_ink, color_ink)
    enhanced = (255 - np.clip((ink - 1) * 12, 0, 255)).astype(np.uint8)
    words = read_words(enhanced)
    if words is None:
        return False
    found = np.zeros(enhanced.shape, np.uint8)
    for word in words:
        if DOMAIN.search(word.text):
            found[bounds(word.box)] = 255
    review |= cv2.resize(found, review.shape[::-1], interpolation=cv2.INTER_NEAREST)
    return True


def check_structure(original, result, marks, review):
    """Compare mark outlines and strong equipment edges with the original image."""
    original_gray, result_gray = (cv2.cvtColor(im, cv2.COLOR_BGR2GRAY) for im in (original, result))
    before, after = (cv2.Canny(im, 45, 100) for im in (original_gray, result_gray))
    _, labels, stats, _ = cv2.connectedComponentsWithStats(marks)
    after_soft = cv2.dilate(after, np.ones((3, 3), np.uint8))
    for index, (x, y, w, h, _) in enumerate(stats[1:], 1):
        area = bounds((x, y, w, h))
        component = labels[area] == index
        source = cv2.Laplacian(original_gray[area], cv2.CV_32F)
        target = cv2.Laplacian(result_gray[area], cv2.CV_32F)
        strokes = component & (np.abs(source) >= 8)
        if np.count_nonzero(strokes) < 25:
            continue
        old, new = source[strokes], target[strokes]
        # Check both matching shapes and how much contrast survives.
        agreement = np.dot(old, new) / max(1, np.linalg.norm(old) * np.linalg.norm(new))
        retained = np.dot(old, new) / max(1, np.dot(old, old))
        if agreement >= .65 and retained >= .32:
            review[area][strokes] = 255
    # Follow long equipment edges that enter and leave a translucent mark.
    # An edge contained inside the mark may simply be watermark lettering.
    if marks.any():
        lines = cv2.HoughLinesP(before, 1, np.pi / 180, 30,
                                minLineLength=45, maxLineGap=3)
        if lines is not None:
            for x0, y0, x1, y1 in lines[:, 0]:
                if marks[y0, x0] or marks[y1, x1]:
                    continue
                count = max(abs(x1 - x0), abs(y1 - y0)) + 1
                xs = np.rint(np.linspace(x0, x1, count)).astype(int)
                ys = np.rint(np.linspace(y0, y1, count)).astype(int)
                inside = (marks[ys, xs] != 0) & (before[ys, xs] != 0)
                lost_line = inside & (after_soft[ys, xs] == 0)
                if lost_line.sum() >= max(8, .45 * inside.sum()):
                    review[ys[lost_line], xs[lost_line]] = 255
    # Check strong edges throughout the image, including regions the detector missed.
    protected = (marks == 0) & (original_gray < 215)
    lost = (before != 0) & (after_soft == 0) & protected
    lost &= cv2.absdiff(original_gray, result_gray) >= 25
    density = cv2.boxFilter(lost.astype(np.float32), -1, (17, 17))
    review[lost & (density >= .13)] = 255


def compare_images(original, result, source_marks):
    """Return regions to review and whether OCR completed on both sides."""
    h, w = original.shape[:2]
    scale = min(1, MAX_SIDE / max(h, w))
    size = max(1, round(w * scale)), max(1, round(h * scale))
    review = np.zeros(size[::-1], np.uint8)
    if result.shape != original.shape:
        # Geometry changed, so region coordinates cannot safely be matched.
        review[:] = 255
        for image in (original, result):
            ih, iw = image.shape[:2]
            factor = min(1, MAX_SIDE / max(ih, iw))
            read_words(cv2.resize(image, (max(1, round(iw * factor)), max(1, round(ih * factor)))))
        return review, False
    before, after = (cv2.resize(im, size, interpolation=cv2.INTER_AREA) for im in (original, result))
    marks = cv2.resize(source_marks, size, interpolation=cv2.INTER_NEAREST)
    check_structure(before, after, marks, review)
    completed = check_text(before, after, marks, review)
    return review, completed
