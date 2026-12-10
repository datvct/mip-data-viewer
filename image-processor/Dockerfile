FROM python:3.11-slim-bookworm AS processor

WORKDIR /app
COPY requirements.txt ./requirements.txt
RUN python -m pip install --no-cache-dir -r requirements.txt

ENV IMAGE_PROCESSOR_HOST=0.0.0.0
ENV IMAGE_PROCESSOR_PORT=8789
EXPOSE 8789
HEALTHCHECK --interval=20s --timeout=3s --start-period=30s --retries=3 \
  CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8789/health', timeout=2)"
CMD ["python", "service.py"]

FROM processor AS withoutbg
COPY requirements-withoutbg.txt ./requirements-withoutbg.txt
ENV HF_HOME=/opt/withoutbg-cache
RUN python -m pip install --no-cache-dir -r requirements-withoutbg.txt \
    && python -c 'from withoutbg import WithoutBG; WithoutBG.open_weights(providers=["CPUExecutionProvider"]).preload()'
ENV HF_HUB_OFFLINE=1 IMAGE_PROCESSOR_PRELOAD_WITHOUTBG=1
COPY . .
HEALTHCHECK --interval=20s --timeout=3s --start-period=180s --retries=3 \
  CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8789/health', timeout=2)"

FROM processor AS standard
COPY . .
