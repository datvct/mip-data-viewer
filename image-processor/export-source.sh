#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "Cách dùng: bash export-source.sh /đường/dẫn/mip-image-processor.zip" >&2
  exit 2
fi

cd -- "$(dirname -- "$0")"
python3 - "$1" <<'PY'
from pathlib import Path
import sys
from zipfile import ZIP_DEFLATED, ZipFile

files = (
    "server.py", "watermark_models.py", "background.py", "contact_overlay.py", "repeated_watermark.py", "text_watermark.py", "image_review.py",
    "standalone.py", "standalone-ui/index.html", "standalone-ui/app.js",
    "standalone-ui/style.css", "requirements.txt", "requirements-lama.txt", "requirements-withoutbg.txt",
    "README-standalone.md", "test_footer_banner.py", "test_watermark_review.py",
)
target = Path(sys.argv[1]).expanduser()
if not target.is_absolute() or target.suffix != ".zip":
    sys.exit("Chỉ định đường dẫn tuyệt đối tới tệp .zip.")
for source in files:
    if not Path(source).is_file():
        sys.exit(f"Thiếu tệp {source}")
with ZipFile(target, "w", compression=ZIP_DEFLATED) as archive:
    for source in files:
        archive.write(source, f"mip-image-processor/{source}")
print(target)
PY
