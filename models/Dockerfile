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
# convert.txt, made from the .in files by the command in their first lines. The
# image's build goes red for the CTranslate2 of PyPI: that wheel holds NVIDIA's
# CUDA runtime and no licence texts.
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

# All models, or one part of them: PART=2/7. The release converts seven parts in
# jobs of their own, pushes each (the stage `part`) to the models' package, and
# gives them to the build in place of the stages part-1 to part-7
# (--build-context part-2=docker-image://...@sha256:...). Here the first holds
# everything and the others nothing.
ARG PART=1/1
RUN python fetch_models.py

FROM scratch AS part-1
COPY --from=convert /models /models
FROM scratch AS part-2
WORKDIR /models
FROM scratch AS part-3
WORKDIR /models
FROM scratch AS part-4
WORKDIR /models
FROM scratch AS part-5
WORKDIR /models
FROM scratch AS part-6
WORKDIR /models
FROM scratch AS part-7
WORKDIR /models

FROM scratch AS converted
COPY --from=part-1 /models /
COPY --from=part-2 /models /
COPY --from=part-3 /models /
COPY --from=part-4 /models /
COPY --from=part-5 /models /
COPY --from=part-6 /models /
COPY --from=part-7 /models /

# What the release pushes of a part. Everybody can pull it, so it carries the
# credits and the licences of the models as the whole image does.
FROM scratch AS part
LABEL org.opencontainers.image.title="viafrei-translator-models (a part)" \
      org.opencontainers.image.description="Some of the OPUS-MT models of Helsinki-NLP, converted; credits and licences in /licenses" \
      org.opencontainers.image.source="https://github.com/mavrovde/viafrei-translator"
COPY --from=part-1 /models /models
COPY --from=papers LICENSE NOTICE /licenses/
COPY --from=papers THIRD_PARTY_LICENSES /licenses/THIRD_PARTY_LICENSES

# No wheel: the image takes the CTranslate2 that requirements.txt names, one built
# by ctranslate2/ and published in this repository's releases. To try another
# wheel of ctranslate2/ before it is published, give its directory instead
# (--build-context wheels=out); one that does not hold just that wheel stops the
# build.
FROM scratch AS wheels
COPY models.json /none

FROM python:3.11.18-slim-bookworm@sha256:239247b4474bd06f64928957080b8b3f0e6b889288c1d1c9cbe77ad489628254
ENV PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1 PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
COPY requirements.txt /tmp/
COPY --from=wheels / /tmp/wheels/
# No installer stays: the server needs none, and each is a package more to watch.
RUN pip install --require-hashes --only-binary :all: -r /tmp/requirements.txt \
 && if [ ! -e /tmp/wheels/none ]; then \
      set -- /tmp/wheels/ctranslate2-*.whl; \
      if [ "$#" -ne 1 ] || [ ! -e "$1" ]; then echo "wheels must hold one wheel of ctranslate2" >&2; exit 1; fi; \
      pip install --no-index --no-deps --force-reinstall "$1"; \
    fi \
 && pip uninstall -y setuptools wheel packaging pip \
 && rm -r /tmp/requirements.txt /tmp/wheels /usr/local/lib/python3.11/ensurepip \
 && useradd --system --uid 10031 --no-create-home translator
LABEL org.opencontainers.image.title="viafrei-translator-models" \
      org.opencontainers.image.description="The model server of viafrei-translator with 21 OPUS-MT models of Helsinki-NLP, converted; credits and licences in /licenses" \
      org.opencontainers.image.url="https://github.com/mavrovde/viafrei-translator" \
      org.opencontainers.image.source="https://github.com/mavrovde/viafrei-translator" \
      org.opencontainers.image.documentation="https://github.com/mavrovde/viafrei-translator/blob/main/docs/container.md"
WORKDIR /app
COPY --from=converted / /models
COPY models.json server.py smoke.py ./
# Every model of the list is there, each file is the converted one, and the
# parts' lists become one.
COPY fetch_models.py ./
RUN python fetch_models.py --check && rm fetch_models.py
COPY --from=papers LICENSE NOTICE /licenses/
COPY --from=papers THIRD_PARTY_LICENSES /licenses/THIRD_PARTY_LICENSES
# The texts of Python and of every package; stops when one is missing. A release
# (RELEASE=1, set by release.yml) also stops when NVIDIA's CUDA runtime is inside.
ARG RELEASE=
COPY licences.py /tmp/
RUN python /tmp/licences.py && rm /tmp/licences.py
USER translator
EXPOSE 8793
HEALTHCHECK --interval=30s --timeout=3s --start-period=60s --retries=3 \
  CMD ["python", "-c", "import urllib.request,sys; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:8793/healthz', timeout=2).status == 200 else 1)"]
CMD ["python", "server.py"]
