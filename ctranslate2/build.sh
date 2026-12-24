#!/usr/bin/env bash
# CTranslate2 and its wheel, with the licence texts of all it holds. Runs in the
# Dockerfile's stage `wheel`; the wheel lies in /out.
#
#   build.sh onednn | mkl | ruy
set -euo pipefail
variant=${1:?usage: build.sh onednn|mkl|ruy}
# Part of the version, so that no one takes this wheel for the published one.
build=1
export SOURCE_DATE_EPOCH=1731000000
# With another compiler some sentences get other words: see the Dockerfile.
if [[ $variant != ruy && $(g++ -dumpfullversion) != 10.3.1 ]]; then
  echo "build: amd64 is built with GCC 10.3.1, this is $(g++ -dumpfullversion)" >&2
  exit 1
fi
text() { # name, file, name of the text
  local name=$1 file=$2 as=$3
  mkdir -p "/licences/$name"
  install -m 0644 "$file" "/licences/$name/$as"
}
submodule() { # directory of the parent, path, url, commit: the commit must be the one the parent names
  local parent=$1 path=$2 url=$3 commit=$4
  [[ $(git -C "$parent" ls-tree HEAD "$path" | awk '{print $3}') == "$commit" ]] || { echo "build: $parent names another commit for $path" >&2; exit 1; }
  rm -rf "${parent:?}/$path"
  ./fetch.sh "$url" "$commit" "$parent/$path"
}

# v4.5.0
./fetch.sh https://github.com/OpenNMT/CTranslate2 383d063daf0bf338a22b491864cb2018eb8efd15 CTranslate2
# What comes as headers was listed by reading these two directories: anything new
# there needs a look, a text and a line in check_wheel.py.
known='include/ctranslate2 include/half_float include/nlohmann third_party/BS_thread_pool_light.hpp third_party/avx512_mathfun.h third_party/avx_mathfun.h third_party/cpu_features third_party/cutlass third_party/cxxopts third_party/googletest third_party/neon_mathfun.h third_party/ruy third_party/spdlog third_party/thrust'
[[ $(git -C CTranslate2 ls-tree --name-only HEAD include/ third_party/ | LC_ALL=C sort | xargs) == "$known" ]] || { echo "build: include/ or third_party/ hold something new" >&2; exit 1; }
submodule CTranslate2 third_party/spdlog https://github.com/gabime/spdlog 76fb40d95455f249bd70824ecfcae7a8f0930fa3
text CTranslate2 CTranslate2/LICENSE LICENSE
text spdlog CTranslate2/third_party/spdlog/LICENSE LICENSE
text fmt CTranslate2/third_party/spdlog/include/spdlog/fmt/bundled/fmt.license.rst LICENSE
text BS_thread_pool texts/BS_thread_pool.txt LICENSE
text nlohmann_json texts/nlohmann_json.txt LICENSE
# Its licence is the block of comments it begins with.
sed '/^\/\//!q' CTranslate2/include/half_float/half.hpp > half.txt
grep -q 'Christian Rau' half.txt || { echo "build: half.hpp does not begin with its licence" >&2; exit 1; }
text half half.txt LICENSE
for f in texts/adapted/*; do text adapted "$f" "${f##*/}"; done

flags=(-DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX=/opt/ctranslate2 -DBUILD_CLI=OFF -DOPENMP_RUNTIME=COMP
  -DWITH_CUDA=OFF -DWITH_CUDNN=OFF -DWITH_TENSOR_PARALLEL=OFF -DWITH_FLASH_ATTN=OFF)
header() { # a file of third_party: its licence is in the comments before its first line of code
  local file=$1
  sed '/^#/,$d' "CTranslate2/third_party/$file"
}
if [[ $variant == ruy ]]; then
  submodule CTranslate2 third_party/ruy https://github.com/google/ruy 363f252289fb7a1fba1703d99196524698cb884d
  submodule CTranslate2/third_party/ruy third_party/cpuinfo https://github.com/pytorch/cpuinfo 082deffc80ce517f81dc2f3aebe6ba671fcd09c9
  text ruy CTranslate2/third_party/ruy/LICENSE LICENSE
  text cpuinfo CTranslate2/third_party/ruy/third_party/cpuinfo/LICENSE LICENSE
  header neon_mathfun.h > mathfun.txt
  flags+=(-DWITH_MKL=OFF -DWITH_OPENBLAS=ON -DWITH_RUY=ON -DCMAKE_PREFIX_PATH=/opt/OpenBLAS)
else
  submodule CTranslate2 third_party/cpu_features https://github.com/google/cpu_features 8a494eb1e158ec2050e5f699a504fbc9b896a43b
  text cpu_features CTranslate2/third_party/cpu_features/LICENSE LICENSE
  { header avx_mathfun.h; cat texts/SIMD_Utils.txt; } > mathfun.txt
  flags+=(-DWITH_DNNL=ON "-DCMAKE_CXX_FLAGS=-msse4.1")
  if [[ $variant == mkl ]]; then
    export MKLROOT=/opt/mkl
    flags+=(-DWITH_MKL=ON -DMKL_ROOT=/opt/mkl)
  else
    flags+=(-DWITH_MKL=OFF)
  fi
fi
grep -qi 'copyright' mathfun.txt && grep -q 'Permission is' mathfun.txt || { echo "build: the maths headers name no licence" >&2; exit 1; }
text mathfun mathfun.txt LICENSE

cmake -S CTranslate2 -B CTranslate2/build "${flags[@]}"
cmake --build CTranslate2/build -j"$(nproc)" --target install

version=CTranslate2/python/ctranslate2/version.py
grep -qx '__version__ = "4.5.0"' "$version"
sed -i "s/\"4.5.0\"/\"4.5.0+cpu.$variant.$build\"/" "$version"
cp CTranslate2/README.md CTranslate2/python/
export CTRANSLATE2_ROOT=/opt/ctranslate2 CMAKE_BUILD_PARALLEL_LEVEL
CMAKE_BUILD_PARALLEL_LEVEL=$(nproc)
pip wheel --no-build-isolation --no-deps --wheel-dir raw CTranslate2/python
text pybind11 "$(find "$(python -c 'import sysconfig; print(sysconfig.get_path("purelib"))')" -path '*pybind11-*.dist-info/LICENSE')" LICENSE

# Takes the libraries that no system promises into the wheel: libctranslate2 and
# libgomp, GCC's OpenMP runtime.
LD_LIBRARY_PATH=/opt/ctranslate2/lib64:/opt/ctranslate2/lib auditwheel repair --wheel-dir repaired raw/*.whl
text libgomp texts/COPYING3 COPYING3
text libgomp texts/COPYING.RUNTIME COPYING.RUNTIME
gomp=$(rpm -qf --qf '%{SOURCERPM}' "$(ldconfig -p | awk '/libgomp\.so\.1 / && !n++ {print $NF}')")
printf 'libgomp is part of GCC. This copy is from the package whose source is\n%s\nof AlmaLinux 8: https://repo.almalinux.org/vault/8/BaseOS/Source/Packages/\n' "$gomp" > /licences/libgomp/NOTICE

wheel unpack --dest unpacked repaired/*.whl
cp -R /licences "$(echo unpacked/*/*.dist-info)/licenses"
mkdir -p /out
wheel pack --dest-dir /out unpacked/*
python check_wheel.py "$variant"
(cd /out && sha256sum ./*.whl)
