#!/usr/bin/env bash
# The libraries CTranslate2 computes with, and their licence texts in
# /licences/<name>/. Runs in the Dockerfile's stage `backend`.
#
#   backend.sh onednn | mkl | ruy
set -euo pipefail
variant=${1:?usage: backend.sh onednn|mkl|ruy}
case "$variant-$(uname -m)" in
  onednn-x86_64 | mkl-x86_64 | ruy-aarch64) ;;
  *) echo "backend: no variant $variant for $(uname -m)" >&2; exit 2 ;;
esac
text() { # name, file, name of the text
  mkdir -p "/licences/$1"
  install -m 0644 "$2" "/licences/$1/$3"
}

if [[ $variant == ruy ]]; then
  # OpenBLAS v0.3.21
  ./fetch.sh https://github.com/OpenMathLib/OpenBLAS b89fb708caa5a5a32de8f4306c4ff132e0228e9a OpenBLAS
  flags=(TARGET=ARMV8 NO_SHARED=1 BUILD_SINGLE=1 NO_LAPACK=1 ONLY_CBLAS=1 USE_OPENMP=1 NUM_THREADS=32 NUM_PARALLEL=8)
  make -C OpenBLAS -j"$(nproc)" "${flags[@]}"
  make -C OpenBLAS install "${flags[@]}"
  text OpenBLAS OpenBLAS/LICENSE LICENSE
  rm -rf OpenBLAS
  exit 0
fi

# oneDNN v3.1.1
./fetch.sh https://github.com/oneapi-src/oneDNN 64f6bcbcbab628e96f33a62c3e975f8535a7bde4 oneDNN
cmake -S oneDNN -B oneDNN/build -DCMAKE_BUILD_TYPE=Release -DONEDNN_LIBRARY_TYPE=STATIC -DONEDNN_BUILD_EXAMPLES=OFF \
  -DONEDNN_BUILD_TESTS=OFF -DONEDNN_ENABLE_WORKLOAD=INFERENCE "-DONEDNN_ENABLE_PRIMITIVE=CONVOLUTION;REORDER" -DONEDNN_BUILD_GRAPH=OFF
cmake --build oneDNN/build -j"$(nproc)" --target install
text oneDNN oneDNN/LICENSE LICENSE
text oneDNN oneDNN/THIRD-PARTY-PROGRAMS NOTICE-THIRD-PARTY-PROGRAMS
rm -rf oneDNN

if [[ $variant == mkl ]]; then
  # Intel's own packages of the version the published wheel holds. They bring
  # their archives to <prefix>/lib and the headers to <prefix>/include.
  pip install --require-hashes --only-binary :all: --no-deps --prefix /opt/mkl -r mkl.txt
  text MKL "$(find /opt/mkl -path '*mkl_static-*.dist-info/LICENSE.txt')" LICENSE
fi
