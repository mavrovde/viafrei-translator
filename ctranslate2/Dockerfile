# CTranslate2 4.5.0 for the CPU alone, built from its source: the published
# wheel for amd64 holds NVIDIA's CUDA runtime, whose terms allow it only on
# systems with NVIDIA's graphics cards.
#
#   docker build --build-arg VARIANT=onednn --output out ctranslate2
#
# It is for linux/amd64. VARIANT:
#   onednn   oneDNN alone
#   mkl      Intel MKL on Intel's processors, else oneDNN, as the published wheel does
#
# Every source is fetched by its commit, which names its content; every package
# has its hash. The versions and flags are those the published wheel was built
# with (python/tools/prepare_build_environment_linux.sh at v4.5.0), without
# CUDA, cuDNN, NCCL and MPI. The result is one wheel that carries the licence
# text of everything compiled into it.
#
# The compiler counts too. The published wheel was built with GCC 10.2.1 on
# manylinux2014, which is no longer kept up; this one is built on manylinux_2_28.
# Its GCC 14 joins other multiplications and additions into one operation (FMA)
# in CTranslate2's kernels for AVX2 than GCC 10 did. The last digits then differ,
# the eight-bit steps after them round otherwise, and some sentences get other
# words. So this is built with GCC 10.3.1 (gcc-toolset-10), whose kernels gave
# the published wheel's scores to the last bit in a test with a made-up model;
# the workflow compares the real ones.

ARG VARIANT=onednn
FROM quay.io/pypa/manylinux_2_28_x86_64:2026.12.24-1@sha256:bebc4d849e2a03ded5255f6ab2bc20accf34e892eb2f2e5d9d8341acf8836058 AS tools
# dnf checks the signature of each package.
RUN dnf -y --setopt=gpgcheck=1 --setopt='*.gpgcheck=1' install \
      gcc-toolset-10-gcc-10.3.1-1.2.el8_5 gcc-toolset-10-gcc-c++-10.3.1-1.2.el8_5 \
      gcc-toolset-10-libstdc++-devel-10.3.1-1.2.el8_5 gcc-toolset-10-binutils-2.35-11.el8 \
    && dnf clean all
ENV PATH=/opt/rh/gcc-toolset-10/root/usr/bin:$PATH
ENV PATH=/opt/python/cp311-cp311/bin:$PATH PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1
WORKDIR /src
COPY requirements.txt fetch.sh backend.sh ./
RUN pip install --require-hashes --only-binary :all: -r requirements.txt

# The libraries below CTranslate2. oneDNN takes more than ten minutes, changes
# seldom and is in both variants, so it is a stage of its own that the
# workflow builds once and keeps in its cache.
FROM tools AS libraries-onednn
RUN ./backend.sh onednn

FROM libraries-onednn AS libraries-mkl
COPY mkl.txt ./
RUN ./backend.sh mkl

FROM libraries-${VARIANT} AS wheel
ARG VARIANT
COPY build.sh check_wheel.py ./
COPY texts texts
RUN ./build.sh "$VARIANT"

FROM scratch
USER 65534:65534
COPY --from=wheel /out /
