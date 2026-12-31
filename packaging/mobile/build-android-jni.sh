#!/bin/sh
# Build the in-process Go obserpd v2.1.0 JNI shared libraries for Android Phone & Tablet.
set -eu

REPO_ROOT=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
GO_DIR="$REPO_ROOT/obserp"
JNI_ROOT="$REPO_ROOT/mobile/android/app/src/main/jniLibs"

# obserpd embeds the git-ignored Vite UI (obserp/internal/kernel/uidist): build it, and never ship the placeholder.
if command -v pnpm >/dev/null 2>&1; then
  pnpm --dir "$REPO_ROOT/ui" install --frozen-lockfile
  pnpm --dir "$REPO_ROOT/ui" build
fi
[ -s "$GO_DIR/internal/kernel/uidist/index.html" ] || { echo "web UI not built and pnpm not on PATH: run pnpm --dir ui build" >&2; exit 1; }

NDK_HOME="${ANDROID_NDK_HOME:-${ANDROID_NDK_ROOT:-}}"
if [ -z "$NDK_HOME" ] && [ -n "${ANDROID_HOME:-}" ] && [ -d "${ANDROID_HOME}/ndk" ]; then
  NDK_HOME=$(ls -1d "${ANDROID_HOME}/ndk/"* 2>/dev/null | sort -V | tail -n 1 || true)
fi

if [ -z "$NDK_HOME" ] || [ ! -d "$NDK_HOME" ]; then
  echo "ANDROID_NDK_HOME is not set or NDK not installed yet; skipping JNI build." >&2
  exit 1
fi

HOST_TAG="darwin-x86_64"
if [ ! -d "$NDK_HOME/toolchains/llvm/prebuilt/$HOST_TAG" ]; then
  HOST_TAG=$(ls -1 "$NDK_HOME/toolchains/llvm/prebuilt" | head -n 1)
fi
TOOLCHAIN="$NDK_HOME/toolchains/llvm/prebuilt/$HOST_TAG/bin"
API="${ANDROID_MIN_SDK:-28}"
# The Android env var is set only by debuggable builds (MainActivity), so the flag is safe here.
GO_LDFLAGS="-s -w"
GO_TAGS=mobileembed
if [ "${OBSERP_QA_FIXTURES:-}" = 1 ]; then
  GO_TAGS=mobileembed,qafixtures
  GO_LDFLAGS="$GO_LDFLAGS -X main.mobileFixturePasswordEnabled=1"
fi
if [ -n "${OBSERP_MOBILE_SERVER_ORIGIN:-}" ]; then
  GO_LDFLAGS="$GO_LDFLAGS -X main.defaultMobileServerOrigin=${OBSERP_MOBILE_SERVER_ORIGIN}"
fi

build_abi() {
  ABI="$1"
  GOARCH_VAL="$2"
  TRIPLE="$3"
  mkdir -p "$JNI_ROOT/$ABI"
  (
    cd "$GO_DIR"
    GOOS=android \
    GOARCH="$GOARCH_VAL" \
    CGO_ENABLED=1 \
    CC="${TOOLCHAIN}/${TRIPLE}${API}-clang" \
    CXX="${TOOLCHAIN}/${TRIPLE}${API}-clang++" \
    go build -tags "$GO_TAGS" -buildmode=c-shared -trimpath -buildvcs=false -ldflags="$GO_LDFLAGS" \
      -o "$JNI_ROOT/$ABI/libobserpd_mobile.so" ./cmd/obserpd
  )
  rm -f "$JNI_ROOT/$ABI/libobserpd_mobile.h"
  echo "Built Android JNI ($ABI) -> $JNI_ROOT/$ABI/libobserpd_mobile.so"
}

build_abi "arm64-v8a" "arm64" "aarch64-linux-android"
build_abi "x86_64" "amd64" "x86_64-linux-android"
