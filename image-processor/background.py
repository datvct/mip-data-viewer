"""Segment an item from its background and export a PNG."""

from functools import lru_cache

import cv2
import numpy as np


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
    return WithoutBG.open_weights(providers=["CPUExecutionProvider"])


def withoutbg_alpha(color):
    try:
        model = withoutbg_model()
        from PIL import Image

        source = Image.fromarray(cv2.cvtColor(color, cv2.COLOR_BGR2RGB))
        cutout = model.remove_background(source)
        opacity = np.asarray(cutout.getchannel("A"))
    except BackgroundEngineError:
        raise
    except Exception as error:
        raise BackgroundEngineError(
            "withoutBG chưa tách được nền. Kiểm tra kết nối tải model hoặc đường dẫn model cục bộ."
        ) from error
    if opacity.shape != color.shape[:2]:
        height, width = color.shape[:2]
        opacity = cv2.resize(opacity, (width, height), interpolation=cv2.INTER_LINEAR)
    return opacity


def change_background(image, background, engine="opencv"):
    """Return a transparent or white-background copy at the original size."""
    if background not in ("transparent", "white"):
        raise ValueError("Chọn nền trắng hoặc nền trong suốt.")
    if engine not in ("opencv", "withoutbg"):
        raise ValueError("Công cụ tách nền không hợp lệ.")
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
    elif engine == "withoutbg":
        opacity = withoutbg_alpha(color)
        if not np.any(opacity > 127):
            raise ValueError("withoutBG chưa nhận diện được sản phẩm trong ảnh.")
    else:
        opacity = segment_item(color)

    if background == "transparent":
        return np.dstack((color, opacity))
    alpha = opacity.astype(np.float32)[:, :, None] / 255
    return np.rint(color * alpha + 255 * (1 - alpha)).astype(np.uint8)


def segment_item(color):
    height, width = color.shape[:2]
    if min(height, width) < 32:
        raise ValueError("Ảnh quá nhỏ để tách nền tự động.")
    scale = min(1, 960 / max(height, width))
    w, h = round(width * scale), round(height * scale)
    if min(w, h) < 8:
        raise ValueError("Ảnh quá hẹp để tách nền tự động.")
    working = cv2.resize(color, (w, h), interpolation=cv2.INTER_AREA)
    mask = background_seeds(working)
    if not np.any(mask == cv2.GC_PR_FGD):
        raise ValueError("Chưa thấy sản phẩm tách biệt với nền.")
    cv2.grabCut(
        working, mask, None, np.zeros((1, 65)), np.zeros((1, 65)),
        3, cv2.GC_INIT_WITH_MASK,
    )
    foreground = ((mask == cv2.GC_FGD) | (mask == cv2.GC_PR_FGD)).astype(np.uint8)
    count = np.count_nonzero(foreground)
    if not .005 * foreground.size <= count <= .995 * foreground.size:
        raise ValueError("Chưa tách được sản phẩm khỏi nền. Hãy thử ảnh có viền nền rõ hơn.")
    # Preserve separate parts and fine cables. Ignore isolated one-pixel noise.
    _, labels, stats, _ = cv2.connectedComponentsWithStats(foreground)
    keep = stats[:, cv2.CC_STAT_AREA] >= 3
    keep[0] = False
    opacity = keep[labels].astype(np.uint8) * 255
    return cv2.resize(opacity, (width, height), interpolation=cv2.INTER_LINEAR)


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
