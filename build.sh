#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")" && pwd)"
VERSION="${VERSION:-0.5.0}"
GO_VERSION="1.26.10"
GO_LINUX_AMD64_SHA256="ccfe7ae822d2c2f41f4fe7c956199967a4dac22d0ee0d2b2bfdb440aab3b20c5"

TARGET="native"
if [[ "${1:-}" == -* ]]; then
  case "$1" in
    --linux-amd64) TARGET="linux-amd64"; shift ;;
    --linux-arm64) TARGET="linux-arm64"; shift ;;
    --native)      TARGET="native"; shift ;;
    -h|--help)
      cat <<'EOF'
Usage: ./build.sh [--native | --linux-amd64 | --linux-arm64] [OUT_DIR]

  --native       Build for the current OS/arch (default)
  --linux-amd64  Cross-build Linux amd64 .so via Docker on Ubuntu 22.04 (GLIBC 2.35)
  --linux-arm64  Cross-build Linux arm64 .so via Docker on Ubuntu 22.04 (GLIBC 2.35)
EOF
      exit 0
      ;;
    *) echo "Unknown option: $1" >&2; exit 2 ;;
  esac
fi

OUT_DIR="${1:-${ROOT_DIR}/dist}"
mkdir -p "${OUT_DIR}"
OUT_DIR="$(cd "${OUT_DIR}" && pwd)"

if [[ "${TARGET}" == "native" ]]; then
  case "$(uname -s)" in
    Darwin) EXT="dylib" ;;
    Linux)  EXT="so" ;;
    MINGW*|MSYS*|CYGWIN*) EXT="dll" ;;
    *) echo "Unsupported OS: $(uname -s)" >&2; exit 1 ;;
  esac

  cd "${ROOT_DIR}"
  out="${OUT_DIR}/factory-droid.${EXT}"
  echo "Building ${out} (v${VERSION})..."
  CGO_ENABLED=1 go build -trimpath -buildvcs=false -buildmode=c-shared \
    -ldflags="-s -w -X main.pluginVersion=${VERSION}" \
    -o "${out}" .
  rm -f "${OUT_DIR}/factory-droid.h"
  echo "Done! Built plugin:"
  ls -lh "${out}"
  exit 0
fi

# Linux cross-build via Docker on Ubuntu 22.04 (GLIBC 2.35 baseline).
if ! command -v docker >/dev/null 2>&1; then
  echo "docker is required for --${TARGET} cross-builds" >&2
  exit 1
fi

case "${TARGET}" in
  linux-amd64)
    GOARCH="amd64"
    CC="gcc"
    CFLAGS="-march=x86-64"
    ARCH_ENV="GOAMD64=v1"
    EXTRA_APT=""
    ;;
  linux-arm64)
    GOARCH="arm64"
    CC="aarch64-linux-gnu-gcc"
    CFLAGS="-march=armv8-a"
    ARCH_ENV="GOARM64=v8.0"
    EXTRA_APT="gcc-aarch64-linux-gnu libc6-dev-arm64-cross"
    ;;
esac

echo "Cross-building linux/${GOARCH} factory-droid.so (v${VERSION}, Ubuntu 22.04 / GLIBC 2.35)..."
docker run --rm --platform linux/amd64 \
  -v "${ROOT_DIR}:/src:ro" \
  -v "${OUT_DIR}:/out" \
  -e VERSION="${VERSION}" \
  -e GO_VERSION="${GO_VERSION}" \
  -e GO_SHA256="${GO_LINUX_AMD64_SHA256}" \
  -e GOARCH="${GOARCH}" \
  -e CC="${CC}" \
  -e CFLAGS="${CFLAGS}" \
  -e ARCH_ENV="${ARCH_ENV}" \
  -e EXTRA_APT="${EXTRA_APT}" \
  ubuntu:22.04 bash -euo pipefail -c '
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq
    apt-get install -y -qq --no-install-recommends ca-certificates curl gcc binutils libc6-dev ${EXTRA_APT}
    curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" -o /tmp/go.tgz
    echo "${GO_SHA256}  /tmp/go.tgz" | sha256sum -c -
    tar -C /usr/local -xzf /tmp/go.tgz
    export PATH="/usr/local/go/bin:${PATH}"
    cp -a /src /tmp/work
    cd /tmp/work
    env CGO_ENABLED=1 GOOS=linux GOARCH="${GOARCH}" CC="${CC}" CGO_CFLAGS="${CFLAGS}" ${ARCH_ENV} \
      go build -trimpath -buildvcs=false -buildmode=c-shared \
      -ldflags="-s -w -X main.pluginVersion=${VERSION}" \
      -o /out/factory-droid.so .
    rm -f /out/factory-droid.h
    chmod 0755 /out/factory-droid.so
    # Verify max GLIBC symbol version <= 2.35
    bad=$(readelf -V /out/factory-droid.so | grep -oE "GLIBC_[0-9]+\.[0-9]+" | sort -uV | awk -F_ "{split(\$2,a,\".\"); if (a[1]>2 || (a[1]==2 && a[2]>35)) print}")
    if [ -n "$bad" ]; then
      echo "ERROR: GLIBC > 2.35 symbols found: $bad" >&2
      exit 1
    fi
    readelf -V /out/factory-droid.so | grep -oE "GLIBC_[0-9]+\.[0-9]+" | sort -uV
    ls -lh /out/factory-droid.so
  '
