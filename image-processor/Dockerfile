FROM python:3.11-slim-bookworm

WORKDIR /app
COPY requirements.txt ./requirements.txt
RUN python -m pip install --no-cache-dir -r requirements.txt
COPY . .

ENV IMAGE_PROCESSOR_HOST=0.0.0.0
ENV IMAGE_PROCESSOR_PORT=8789
EXPOSE 8789
HEALTHCHECK --interval=20s --timeout=3s --start-period=30s --retries=3 \
  CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8789/health', timeout=2)"
CMD ["python", "service.py"]
