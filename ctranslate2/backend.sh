#!/usr/bin/env bash
# The libraries CTranslate2 computes with, and their licence texts in
# /licences/<name>/. Runs in the Dockerfile's stages `libraries-...`; mkl runs on
# top of onednn, whose library that variant holds too.
#
#   backend.sh onednn | mkl
set -euo pipefail
variant=${1:?usage: backend.sh onednn|mkl}
case "$variant-$(uname -m)" in
  onednn-x86_64 | mkl-x86_64) ;;
  *) echo "backend: no variant $variant for $(uname -m)" >&2; exit 2 ;;
esac
# With another compiler some sentences get other words: see the Dockerfile.
if [[ $(g++ -dumpfullversion) != 10.3.1 ]]; then
  echo "backend: it is built with GCC 10.3.1, this is $(g++ -dumpfullversion)" >&2
  exit 1
fi
text() { # name, file, name of the text
  local name=$1 file=$2 as=$3
  mkdir -p "/licences/$name"
  install -m 0644 "$file" "/licences/$name/$as"
}

if [[ $variant == mkl ]]; then
  # Intel's own packages of the version the published wheel holds. They bring
  # their archives to <prefix>/lib and the headers to <prefix>/include.
  pip install --require-hashes --only-binary :all: --no-deps --prefix /opt/mkl -r mkl.txt
  text MKL "$(find /opt/mkl -path '*mkl_static-*.dist-info/LICENSE.txt')" LICENSE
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
