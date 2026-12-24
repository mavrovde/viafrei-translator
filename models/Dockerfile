# The model server of viafrei-translator: Opus-MT on CTranslate2, int8.
#
#   docker build -t viafrei-translator-models:local --build-context papers=. models
#
# The converter stage downloads the twenty-one pinned models from the Hugging
# Face hub at their pinned REVISION COMMITS, verifies every file's hash against
# models.json (fetch_models.py: a mismatch fails the build, so the image either
# carries exactly the pinned weights or does not exist), and converts each to
# int8. No weight is in the repository. The runtime stage carries the converted
# models, the manifest and the stdlib server: no torch, no transformers, no
# network use.
#
# Every package of both stages is pinned with its hashes: requirements.txt and
# convert.txt, made from the .in files by the command in their first lines.
#
# Licences of the models: see NOTICE. It, LICENSE and THIRD_PARTY_LICENSES lie
# at the repository's root, which the build is given as the context `papers`;
# the image carries them, as the licences of the models ask.

FROM --platform=$BUILDPLATFORM python:3.11.18-slim-bookworm@sha256:239247b4474bd06f64928957080b8b3f0e6b889288c1d1c9cbe77ad489628254 AS convert
ENV PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1
WORKDIR /build
COPY convert.txt ./
RUN pip install --require-hashes --only-binary :all: -r convert.txt
COPY models.json fetch_models.py ./
# How often a lost download is tried, and the first wait in seconds (fetch_models.py).
ARG FETCH_TRIES=5
ARG FETCH_WAIT_S=2
RUN python fetch_models.py models.json /models

FROM python:3.11.18-slim-bookworm@sha256:239247b4474bd06f64928957080b8b3f0e6b889288c1d1c9cbe77ad489628254
ENV PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1 PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
COPY requirements.txt /tmp/
# No installer stays: the server needs none, and each is a package more to watch.
RUN pip install --require-hashes --only-binary :all: -r /tmp/requirements.txt \
 && pip uninstall -y setuptools wheel packaging pip \
 && rm -r /tmp/requirements.txt /usr/local/lib/python3.11/ensurepip \
 && useradd --system --uid 10031 --no-create-home translator
WORKDIR /app
COPY --from=convert /models /models
COPY models.json server.py smoke.py ./
COPY --from=papers LICENSE NOTICE /licenses/
COPY --from=papers THIRD_PARTY_LICENSES /licenses/THIRD_PARTY_LICENSES
# The texts of Python and of every package; stops when one is missing. A release
# (RELEASE=1, set by release.yml) also stops when NVIDIA's CUDA runtime is inside.
ARG RELEASE=
COPY licences.py /tmp/
RUN python /tmp/licences.py /licenses/THIRD_PARTY_LICENSES /licenses/packages ${RELEASE:+--release} && rm /tmp/licences.py
USER translator
EXPOSE 8793
HEALTHCHECK --interval=30s --timeout=3s --start-period=60s --retries=3 \
  CMD ["python", "-c", "import urllib.request,sys; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:8793/healthz', timeout=2).status == 200 else 1)"]
CMD ["python", "server.py"]
