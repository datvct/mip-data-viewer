const typesByExtension = {
  svg: "image/svg+xml",
  png: "image/png",
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  webp: "image/webp",
  gif: "image/gif",
  bmp: "image/bmp",
  avif: "image/avif",
  ico: "image/x-icon",
};

export const imageMimeTypes = new Set([...Object.values(typesByExtension), "image/vnd.microsoft.icon", "image/x-ms-bmp"]);
export const imageAccept = [
  ...imageMimeTypes,
  ...Object.keys(typesByExtension).map((extension) => "." + extension),
].join(",");
const processingTypes = new Set(["image/png", "image/jpeg", "image/webp"]);
export const processorImageBytes = 10 * 1024 * 1024;
const processorImagePixels = 12_000_000;
const processorImageSide = 4096;

export async function prepareImage(file, { logo = false } = {}) {
  const extension = file.name?.split(".").at(-1)?.toLowerCase();
  const type = imageMimeTypes.has(file.type) ? file.type
    : (Object.hasOwn(typesByExtension, extension) ? typesByExtension[extension] : "");
  if (!type) throw new Error("Chọn ảnh SVG, PNG, JPG, WebP, GIF, BMP, AVIF hoặc ICO.");
  const blob = file.type === type ? file : new Blob([file], { type });

  if (type === "image/svg+xml") {
    // Use the image decoder and keep a raster copy for compositing and export.
    const url = URL.createObjectURL(blob);
    try {
      const image = new Image();
      image.src = url;
      await image.decode().catch(() => {
        throw new Error("Không đọc được ảnh SVG.");
      });
      return await rasterize(image, image.naturalWidth, image.naturalHeight, { logo, vector: true });
    } finally {
      URL.revokeObjectURL(url);
    }
  }

  const image = await createImageBitmap(blob).catch(() => {
    throw new Error("Không đọc được tệp ảnh. Hãy kiểm tra định dạng ảnh.");
  });
  try {
    if (processingTypes.has(type) && blob.size <= processorImageBytes &&
      image.width * image.height <= processorImagePixels &&
      Math.max(image.width, image.height) <= processorImageSide) return blob;
    return await rasterize(image, image.width, image.height, { logo });
  } finally {
    image.close();
  }
}

async function rasterize(image, width, height, { logo, vector = false }) {
  if (!width || !height) throw new Error("Ảnh không có kích thước hợp lệ.");
  const longest = Math.max(width, height);
  const scale = logo ? 1600 / longest
    : Math.min(processorImageSide / longest, Math.sqrt(processorImagePixels / (width * height)));
  const factor = logo && vector ? scale : Math.min(1, scale);
  const canvas = document.createElement("canvas");
  canvas.width = Math.max(1, Math.floor(width * factor));
  canvas.height = Math.max(1, Math.floor(height * factor));
  const encode = (type, quality) => new Promise((resolve) => canvas.toBlob(resolve, type, quality));
  while (true) {
    const context = canvas.getContext("2d");
    context.imageSmoothingQuality = "high";
    context.drawImage(image, 0, 0, canvas.width, canvas.height);
    const png = await encode("image/png");
    if (png?.size && png.size <= processorImageBytes) return png;
    const webp = await encode("image/webp", .93);
    if (webp?.type === "image/webp" && webp.size && webp.size <= processorImageBytes) return webp;
    if ((!png && !webp) || (canvas.width === 1 && canvas.height === 1)) {
      throw new Error("Không thể chuyển ảnh sang định dạng xử lý.");
    }
    canvas.width = Math.max(1, Math.floor(canvas.width * .8));
    canvas.height = Math.max(1, Math.floor(canvas.height * .8));
  }
}
