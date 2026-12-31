#!/bin/sh
# Build the in-process Go obserpd v2.1.0 static C-archive for Xcode (iPhone, iPad, and Simulators).
set -eu

REPO_ROOT=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
GO_DIR="$REPO_ROOT/obserp"
OUT_DIR="${BUILT_PRODUCTS_DIR:?BUILT_PRODUCTS_DIR required}/obserpd"
mkdir -p "$OUT_DIR"

export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"

# obserpd embeds the git-ignored Vite UI (obserp/internal/kernel/uidist): build it, and never ship the placeholder.
if command -v pnpm >/dev/null 2>&1; then
  pnpm --dir "$REPO_ROOT/ui" install --frozen-lockfile
  pnpm --dir "$REPO_ROOT/ui" build
fi
[ -s "$GO_DIR/internal/kernel/uidist/index.html" ] || { echo "web UI not built and pnpm not on PATH: run pnpm --dir ui build" >&2; exit 1; }

PLATFORM="${PLATFORM_NAME:-iphonesimulator}"
SDK_PATH="${SDKROOT:-$(xcrun --sdk "$PLATFORM" --show-sdk-path)}"
CC_BIN=$(xcrun --sdk "$PLATFORM" -f clang)
CXX_BIN=$(xcrun --sdk "$PLATFORM" -f clang++)
MIN_IOS="${IPHONEOS_DEPLOYMENT_TARGET:-15.0}"

MOBILE_SERVER_ORIGIN="${OBSERP_MOBILE_SERVER_ORIGIN:-}"
if [ -z "$MOBILE_SERVER_ORIGIN" ] && [ "${CONFIGURATION:-Debug}" = "Debug" ]; then
  MOBILE_SERVER_ORIGIN="https://obserp-dev.example.ts.net:3443"
fi
GO_LDFLAGS="-s -w"
GO_TAGS=mobileembed
if [ "${CONFIGURATION:-Debug}" = Debug ] && [ "${OBSERP_QA_FIXTURES:-}" = 1 ]; then
  GO_TAGS=mobileembed,qafixtures
  # Fixture-only QA sign-in password (OBSERP_MOBILE_FIXTURE_PASSWORD); never linked into Release.
  GO_LDFLAGS="$GO_LDFLAGS -X main.mobileFixturePasswordEnabled=1"
fi
if [ -n "$MOBILE_SERVER_ORIGIN" ]; then
  GO_LDFLAGS="$GO_LDFLAGS -X main.defaultMobileServerOrigin=$MOBILE_SERVER_ORIGIN"
fi

# Determine target architecture (Simulator may request arm64 or x86_64; physical iPhone/iPad is arm64).
TARGET_ARCHS="${ARCHS:-arm64}"
BUILT_SLICES=""

for ARCH in $TARGET_ARCHS; do
  case "$ARCH" in
    arm64)  GOARCH_VAL="arm64" ;;
    x86_64) GOARCH_VAL="amd64" ;;
    *)
      echo "Unsupported iOS architecture: $ARCH" >&2
      exit 1
      ;;
  esac

  if [ "$PLATFORM" = "iphonesimulator" ]; then
    MIN_FLAG="-mios-simulator-version-min=${MIN_IOS}"
  else
    MIN_FLAG="-miphoneos-version-min=${MIN_IOS}"
  fi

  CFLAGS="-isysroot ${SDK_PATH} ${MIN_FLAG} -arch ${ARCH}"
  SLICE_OUT="${OUT_DIR}/libobserpd_mobile_${ARCH}.a"

  (
    cd "$GO_DIR"
    GOOS=ios \
    GOARCH="$GOARCH_VAL" \
    CGO_ENABLED=1 \
    CC="$CC_BIN" \
    CXX="$CXX_BIN" \
    CGO_CFLAGS="$CFLAGS" \
    CGO_LDFLAGS="$CFLAGS" \
    go build -tags "$GO_TAGS" -buildmode=c-archive -trimpath -buildvcs=false -ldflags="$GO_LDFLAGS" -o "$SLICE_OUT" ./cmd/obserpd
  )
  BUILT_SLICES="$BUILT_SLICES $SLICE_OUT"
done

set -- $BUILT_SLICES
if [ "$#" -eq 1 ]; then
  cp -f "$1" "${OUT_DIR}/libobserpd_mobile.a"
  cp -f "${1%.a}.h" "${OUT_DIR}/libobserpd_mobile.h"
else
  xcrun lipo -create "$@" -output "${OUT_DIR}/libobserpd_mobile.a"
  cp -f "${1%.a}.h" "${OUT_DIR}/libobserpd_mobile.h"
fi

echo "Built obserpd v2.1.0 C-archive (${PLATFORM}: ${TARGET_ARCHS}) -> ${OUT_DIR}/libobserpd_mobile.a"
