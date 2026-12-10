export async function eraseBackgroundStroke(source, stroke, background, region) {
  const image = await createImageBitmap(source);
  try {
    const canvas = document.createElement("canvas");
    canvas.width = image.width;
    canvas.height = image.height;
    const context = canvas.getContext("2d");
    context.drawImage(image, 0, 0);
    context.globalCompositeOperation = "destination-out";
    const left = Math.round((region?.left ?? 0) * canvas.width);
    const top = Math.round((region?.top ?? 0) * canvas.height);
    const right = Math.round((region?.right ?? 1) * canvas.width);
    const bottom = Math.round((region?.bottom ?? 1) * canvas.height);
    context.drawImage(stroke, left, top, Math.max(1, right - left), Math.max(1, bottom - top));
    if (background === "white") {
      context.globalCompositeOperation = "destination-over";
      context.fillStyle = "#fff";
      context.fillRect(0, 0, canvas.width, canvas.height);
    }
    return await new Promise((resolve, reject) => {
      canvas.toBlob((blob) => {
        if (blob) resolve(blob);
        else reject(new Error("Không thể xuất ảnh sau khi tô nền."));
      }, "image/png");
    });
  } finally {
    image.close();
  }
}
