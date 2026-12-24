# The model server of viafrei-translator: Opus-MT on CTranslate2, int8.
#
#   docker build -t viafrei-translator-models:local models
#
# The converter stage downloads the twenty-one pinned models from the Hugging
# Face hub at their pinned REVISION COMMITS, verifies every file's hash against
# models.json (fetch_models.py: a mismatch fails the build, so the image either
# carries exactly the pinned weights or does not exist), and converts each to
# int8. No weight is in the repository. The runtime stage carries the converted
# models, the manifest and the stdlib server: no torch, no transformers, no
# network use.
#
# Licences of the models: see NOTICE.

FROM python:3.11.14-slim-bookworm@sha256:65a93d69fa75478d554f4ad27c85c1e69fa184956261b4301ebaf6dbb0a3543d AS convert
ENV PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1
RUN pip install --index-url https://download.pytorch.org/whl/cpu torch==2.5.1 \
 && pip install ctranslate2==4.5.0 transformers==4.46.3 sentencepiece==0.2.0
WORKDIR /build
COPY models.json fetch_models.py ./
RUN python fetch_models.py models.json /models

FROM python:3.11.14-slim-bookworm@sha256:65a93d69fa75478d554f4ad27c85c1e69fa184956261b4301ebaf6dbb0a3543d
ENV PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1 PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
RUN pip install ctranslate2==4.5.0 sentencepiece==0.2.0 \
 && useradd --system --uid 10031 --no-create-home translator
WORKDIR /app
COPY --from=convert /models /models
COPY models.json server.py smoke.py ./
USER translator
EXPOSE 8793
HEALTHCHECK --interval=30s --timeout=3s --start-period=60s --retries=3 \
  CMD ["python", "-c", "import urllib.request,sys; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:8793/healthz', timeout=2).status == 200 else 1)"]
CMD ["python", "server.py"]
