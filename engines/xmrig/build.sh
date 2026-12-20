#!/bin/bash
# Runs inside the toolchain container with no network:
#   /src      pinned source archives (read-only)
#   /patches  the patches to apply, in order (read-only)
#   /out      where the binary is written
# SOURCE_DATE_EPOCH comes from sources.lock via scripts/build-xmrig.sh.
set -euo pipefail

: "${SOURCE_DATE_EPOCH:?set by scripts/build-xmrig.sh}"
export LC_ALL=C TZ=UTC
umask 022

# Every build happens under the same path, and -ffile-prefix-map erases it
# anyway, so no path from this container ends up in the binary.
B=/build
DEPS=$B/deps
FLAGS="-O2 -ffile-prefix-map=$B=. -Wdate-time"
export CFLAGS="$FLAGS" CXXFLAGS="$FLAGS"
# No build-id: it is a hash of the link inputs and adds nothing a SHA256 of
# the file does not already give.
export LDFLAGS="-Wl,--build-id=none"
JOBS=$(nproc)

mkdir -p $B $DEPS/include $DEPS/lib
cd $B
for a in /src/*.tar.gz; do tar -xzf "$a" --no-same-owner; done

# Patches first: they take a second, and a patch that no longer applies after
# a version bump should fail the build before minutes of dependency compiling.
(
  cd xmrig-*
  for p in /patches/*.patch; do
    echo "applying $(basename "$p")"
    patch -p1 < "$p"
  done
)

# The dependency builds follow xmrig's scripts/build.{uv,hwloc,openssl3}.sh,
# minus their downloads.
(
  cd libuv-v*
  sh autogen.sh
  ./configure --disable-shared
  make -j"$JOBS"
  cp -r include $DEPS/ && cp .libs/libuv.a $DEPS/lib/
)
(
  cd hwloc-*
  ./configure --disable-shared --enable-static --disable-io --disable-libudev --disable-libxml2
  make -j"$JOBS"
  cp -r include $DEPS/ && cp hwloc/.libs/libhwloc.a $DEPS/lib/
)
(
  cd openssl-*
  # Upstream's feature list, which drops everything xmrig never calls. Its two
  # section flags go in through CFLAGS because OpenSSL refuses to configure
  # when flags come both from the environment and the command line.
  CFLAGS="$FLAGS -ffunction-sections -fdata-sections" \
  ./config no-shared no-module no-dso no-pinshared no-apps no-tests no-docs no-makedepend \
    no-legacy no-engine no-autoload-config no-ssl3 no-dtls no-srp no-comp no-quic \
    no-aria no-bf no-blake2 no-camellia no-cast no-des no-idea no-md4 no-mdc2 no-ocb no-rc2 no-rc4 \
    no-rmd160 no-seed no-siv no-sm2 no-sm3 no-sm4 no-whirlpool no-argon2 no-scrypt no-ec2m no-dsa \
    no-gost no-ml-dsa no-slh-dsa no-cms no-ts no-ct no-cmp no-srtp no-rfc3779 no-http no-ui-console \
    no-integrity-only-ciphers no-tls-deprecated-ec no-multiblock
  make -j"$JOBS"
  cp -r include $DEPS/ && cp libcrypto.a libssl.a $DEPS/lib/
)

cd $B/xmrig-*

# GPU backends off: kind-miner mines on the CPU only, and OpenCL/CUDA loaders
# are code and library lookups it has no use for. Everything else stays at
# upstream's defaults.
#
# XMRIG_ARM_NATIVE_SUPPORTED=OFF: since 6.27, xmrig looks at the CPU it is being
# compiled on and, on some ARMv9 cores, switches to -mcpu=native. The arm64
# binary would then depend on the builder's CPU, so it could not be reproduced
# elsewhere and might not run on an older core. Answering the compiler check in
# advance keeps the generic ARMv8 flags everywhere; x86_64 never asks.
mkdir build && cd build
cmake .. -DXMRIG_DEPS=$DEPS -DBUILD_STATIC=ON \
  -DWITH_OPENCL=OFF -DWITH_CUDA=OFF \
  -DXMRIG_ARM_NATIVE_SUPPORTED=OFF \
  -DCMAKE_BUILD_TYPE=Release
make -j"$JOBS"
strip xmrig

install -m 0755 xmrig /out/xmrig
