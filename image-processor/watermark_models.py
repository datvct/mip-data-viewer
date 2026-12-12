"""Local ONNX watermark detection and masked image completion."""
import hashlib
import os
import sys
from functools import lru_cache
from pathlib import Path
from urllib.request import urlopen

import cv2
import numpy as np

ROOT = Path(os.getenv("WATERMARK_MODELS", Path(sys.prefix) / "models"))
MODELS = {
    "yolo": (
        "ayan4m1/Watermark-Detection-YOLO11-ONNX/resolve/"
        "7ff5f79c5d6c2b72b5be446eff47c7e2c4eede13/onnx/model.onnx",
        "f3638870eedb2ac4ea202d25da35ac2ae520ba33d572479d1d9cfc671aaa253e",
    ),
    "lama": (
        "Carve/LaMa-ONNX/resolve/"
        "c3c0c9e468934d62e79c329e35d82dd09ff8c444/lama_fp32.onnx",
        "1faef5301d78db7dda502fe59966957ec4b79dd64e16f03ed96913c7a4eb68d6",
    ),
}


def file_digest(path):
    checksum = hashlib.sha256()
    with path.open("rb") as source:
        while chunk := source.read(1024 * 1024):
            checksum.update(chunk)
    return checksum.hexdigest()


def install():
    ROOT.mkdir(parents=True, exist_ok=True)
    for name, (url, digest) in MODELS.items():
        path = ROOT / f"{name}.onnx"
        if path.exists() and file_digest(path) == digest:
            continue
        temp = path.with_suffix(".part")
        checksum = hashlib.sha256()
        try:
            print(f"Đang tải {name}...", flush=True)
            with urlopen("https://huggingface.co/" + url, timeout=90) as src, temp.open("wb") as out:
                while chunk := src.read(1024 * 1024):
                    checksum.update(chunk)
                    out.write(chunk)
            if checksum.hexdigest() != digest:
                raise ValueError(f"Invalid {name} checksum")
            temp.replace(path)
        finally:
            temp.unlink(missing_ok=True)


@lru_cache(maxsize=2)
def session(name):
    import onnxruntime as ort
    options = ort.SessionOptions()
    options.intra_op_num_threads = 2
    return ort.InferenceSession(str(ROOT / f"{name}.onnx"), options,
                                providers=["CPUExecutionProvider"])


def detect(image):
    model = session("yolo")
    blob = cv2.dnn.blobFromImage(image, 1/255, (640, 640), swapRB=True)
    boxes = model.run(None, {model.get_inputs()[0].name: blob})[0][0].T
    h, w = image.shape[:2]
    mask = np.zeros((h, w), np.uint8)
    for x, y, width, height, score in boxes[boxes[:, 4] >= .2]:
        if width * height > .15 * 640**2:
            continue
        x0, x1 = np.rint((x + np.array([-.5, .5])*width)*w/640).astype(int)
        y0, y1 = np.rint((y + np.array([-.5, .5])*height)*h/640).astype(int)
        mask[max(0,y0):max(0,y1), max(0,x0):max(0,x1)] = 255
    return mask


def complete(image, mask):
    model = session("lama")
    h, w = mask.shape
    side = max(h, w)
    square = cv2.copyMakeBorder(image, 0, side-h, 0, side-w, cv2.BORDER_REFLECT)
    region = cv2.copyMakeBorder(mask, 0, side-h, 0, side-w, cv2.BORDER_REFLECT)
    rgb = cv2.dnn.blobFromImage(square, 1/255, (512, 512), swapRB=True)
    selection = cv2.resize(region, (512, 512), interpolation=cv2.INTER_NEAREST)
    inputs = model.get_inputs()
    output = model.run(None, {inputs[0].name: rgb,
                              inputs[1].name: (selection > 0).astype('f')[None,None]})[0]
    pixels = output[0].transpose(1, 2, 0)[:, :, ::-1]
    result = cv2.resize(pixels.astype('f'), (side, side))[:h, :w]
    return np.clip(result, 0, 255).astype(np.uint8)


def check_ready():
    """Fail before accepting requests if either model cannot run offline."""
    for name, (_, digest) in MODELS.items():
        if file_digest(ROOT / f"{name}.onnx") != digest:
            raise RuntimeError(f"Invalid {name} checksum")
    image = np.full((128, 128, 3), 128, np.uint8)
    mask = detect(image)
    mask[48:80, 48:80] = 255
    result = complete(image, mask)
    if result.shape != image.shape or result.mean() < 1:
        raise RuntimeError("Invalid LaMA inference output")


if __name__ == "__main__":
    install()
