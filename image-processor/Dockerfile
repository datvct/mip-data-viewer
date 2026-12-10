FROM python:3.11-slim-bookworm AS processor

WORKDIR /app
COPY requirements.txt ./requirements.txt
RUN --mount=type=cache,target=/root/.cache/pip \
    python -m pip install --timeout 60 -r requirements.txt
COPY . .

ENV IMAGE_PROCESSOR_HOST=0.0.0.0
ENV IMAGE_PROCESSOR_PORT=8789
EXPOSE 8789
HEALTHCHECK --interval=20s --timeout=3s --start-period=30s --retries=3 \
  CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8789/health', timeout=2)"
CMD ["python", "service.py"]

FROM processor AS withoutbg
COPY requirements-withoutbg.txt ./requirements-withoutbg.txt
RUN --mount=type=cache,target=/root/.cache/pip \
    python -m pip install --timeout 60 -r requirements-withoutbg.txt \
    && python -c 'import onnxruntime; from withoutbg import WithoutBG; assert "CPUExecutionProvider" in onnxruntime.get_available_providers()'

FROM processor AS standard
COPY . .
