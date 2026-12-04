#!/bin/bash

# FEDERaiDE-Lite is a TUI agent harness that runs (almost) everywhere.
# Copyright (C) 2026-2027  ROCK LAB PRIVATE LIMITED
#
# This program is free software: you can redistribute it and/or modify
# it under the terms of the GNU Affero General Public License as published
# by the Free Software Foundation, either version 3 of the License, or
# (at your option) any later version.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
# GNU Affero General Public License for more details.
#
# You should have received a copy of the GNU Affero General Public License
# along with this program.  If not, see <https://www.gnu.org/licenses/>.

set -e

OUT_DIR="build"
mkdir -p "$OUT_DIR"

# Parse arguments
BLOATED=false
TARGET="all"

for arg in "$@"; do
    case "$arg" in
        -bloated|--bloated)
            BLOATED=true
            ;;
        *)
            TARGET="$arg"
            ;;
    esac
done

# Configure size optimization flags
COMMON_FLAGS=()
COMMON_LDFLAGS=""

if [ "$BLOATED" = false ]; then
    COMMON_FLAGS+=(-trimpath)
    COMMON_LDFLAGS="-s -w"
    echo "==> Mode: COMPACT (symbols stripped, -trimpath enabled)"
else
    echo "==> Mode: BLOATED (debug symbols retained)"
fi

build_host() {
    echo "==> Building host (fedlite)..."
    CGO_ENABLED=0 go build "${COMMON_FLAGS[@]}" \
        ${COMMON_LDFLAGS:+-ldflags="$COMMON_LDFLAGS"} \
        -o "$OUT_DIR/fedlite" ./cmd/fedlite
}

build_win() {
    echo "==> Building Windows amd64 (fedlite.exe)..."
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build "${COMMON_FLAGS[@]}" \
        ${COMMON_LDFLAGS:+-ldflags="$COMMON_LDFLAGS"} \
        -o "$OUT_DIR/fedlite.exe" ./cmd/fedlite
}

build_macos() {
    local arch asset
    for arch in amd64 arm64; do
        asset="fedlite-darwin-$arch"
        echo "==> Building macOS $arch ($asset)..."
        GOOS=darwin GOARCH="$arch" CGO_ENABLED=0 go build "${COMMON_FLAGS[@]}" \
            ${COMMON_LDFLAGS:+-ldflags="$COMMON_LDFLAGS"} \
            -o "$OUT_DIR/$asset" ./cmd/fedlite
    done
}

build_android_arm64() (
    echo "==> Building Android arm64 (fedlite-android-arm64)..."
    # Android inherits Go's Linux build tags. Keep it outside the iSH libc fork.
    local android_moddir
    android_moddir=$(mktemp -d)
    trap 'rm -f "$android_moddir/android.mod" "$android_moddir/android.sum"; rmdir "$android_moddir"' EXIT
    cp go.mod "$android_moddir/android.mod"
    cp go.sum "$android_moddir/android.sum"
    go mod edit -modfile="$android_moddir/android.mod" -dropreplace=modernc.org/libc
    GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -mod=mod -modfile="$android_moddir/android.mod" "${COMMON_FLAGS[@]}" \
        ${COMMON_LDFLAGS:+-ldflags="$COMMON_LDFLAGS"} \
        -o "$OUT_DIR/fedlite-android-arm64" ./cmd/fedlite
)

build_iphone() {
    STAMP=$(date -u +%Y%m%d-%H%M%S)
    echo "==> Building iPhone/iSH (fedlite-iphone, Stamp=$STAMP)..."

    # Combine compact strip flags (if enabled) with target-specific ldflags
    IPHONE_LDFLAGS="-checklinkname=0 -X main.buildStamp=$STAMP -X runtime.godebugDefault=asyncpreemptoff=1"
    if [ "$BLOATED" = false ]; then
        IPHONE_LDFLAGS="-s -w $IPHONE_LDFLAGS"
    fi

    GOEXPERIMENT=nogreenteagc GOOS=linux GOARCH=386 GO386=softfloat CGO_ENABLED=0 \
        go build "${COMMON_FLAGS[@]}" \
        -ldflags="$IPHONE_LDFLAGS" \
        -o "$OUT_DIR/fedlite-iphone" ./cmd/iphone
}

build_all() {
    build_host
    build_win
    build_macos
    build_android_arm64
    build_iphone
    echo ""
    echo "All builds completed in '$OUT_DIR/'!"
}

# Target selection
case "$TARGET" in
    all)
        build_all
        ;;
    host)
        build_host
        ;;
    win|windows)
        build_win
        ;;
    mac|macos|darwin)
        build_macos
        ;;
    droid|droid64|android-arm64|android)
        build_android_arm64
        ;;
    iphone|ish)
        build_iphone
        ;;
    clean)
        echo "Cleaning $OUT_DIR..."
        rm -rf "$OUT_DIR"
        ;;
    *)
        echo "Usage: $0 [all|host|win|macos|android|droid64|iphone|clean] [-bloated]"
        exit 1
        ;;
esac
