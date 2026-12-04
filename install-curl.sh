#!/bin/sh
set -e

REPO="ROCK-LAB-PRIVATE-LIMITED/federaide-lite"
BINARY_NAME="fedlite"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m | tr '[:upper:]' '[:lower:]')"
TARGET_ASSET=""

# 1. Detect device / architecture
if [ -d "/data/data/com.termux" ] || [ -n "$TERMUX_VERSION" ]; then
    # The Termux userspace can be 32-bit even when the kernel is 64-bit.
    ANDROID_ARCH=$(dpkg --print-architecture 2>/dev/null) || ANDROID_ARCH="$ARCH"
    case "$ANDROID_ARCH" in
        aarch64|arm64) TARGET_ASSET="fedlite-android-arm64" ;;
        arm|armhf|armv7l|armv8l) TARGET_ASSET="fedlite-android-arm" ;;
        *) echo "[-] Unsupported Android architecture: $ANDROID_ARCH"; exit 1 ;;
    esac
elif [ -f "/proc/ish/version" ] || grep -qi "ish" /proc/version 2>/dev/null; then
    TARGET_ASSET="fedlite-iphone"
else
    case "$OS" in
        linux)
            case "$ARCH" in
                x86_64|amd64) TARGET_ASSET="fedlite" ;;
                i386|i686) TARGET_ASSET="fedlite-iphone" ;;
                aarch64|arm64) TARGET_ASSET="fedlite-android-arm64" ;;
                *) echo "[-] Unsupported Linux architecture: $ARCH"; exit 1 ;;
            esac
            ;;
        darwin)
            case "$ARCH" in
                x86_64|amd64) TARGET_ASSET="fedlite-darwin-amd64" ;;
                aarch64|arm64) TARGET_ASSET="fedlite-darwin-arm64" ;;
                *) echo "[-] Unsupported macOS architecture: $ARCH"; exit 1 ;;
            esac
            ;;
        *)
            echo "[-] Unsupported OS: $OS"; exit 1
            ;;
    esac
fi

RELEASE_API="https://api.github.com/repos/$REPO/releases/latest"
if ! RELEASE_JSON=$(curl -fsSL "$RELEASE_API"); then
    echo "[-] Could not look up the latest fedlite release." >&2
    exit 1
fi
RELEASE_TAG=$(printf '%s\n' "$RELEASE_JSON" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')
case "$RELEASE_TAG" in
    ''|*[!a-zA-Z0-9._+-]*) echo "[-] Invalid fedlite release tag." >&2; exit 1 ;;
esac
RELEASE_URL="https://github.com/$REPO/releases/download/$RELEASE_TAG"
VERSIONED_ASSET="$TARGET_ASSET-$RELEASE_TAG"
# Older releases used the unversioned asset name.
case "$RELEASE_JSON" in
    *"\"$RELEASE_URL/$VERSIONED_ASSET\""*) TARGET_ASSET="$VERSIONED_ASSET" ;;
    *"\"$RELEASE_URL/$TARGET_ASSET\""*) ;;
    *) echo "[-] No fedlite $RELEASE_TAG download for $TARGET_ASSET." >&2; exit 1 ;;
esac
DOWNLOAD_URL="$RELEASE_URL/$TARGET_ASSET"

# 2. Pick the best directory already present in $PATH
INSTALL_DIR=""

if [ -n "$PREFIX" ] && [ -d "$PREFIX/bin" ] && [ -w "$PREFIX/bin" ]; then
    INSTALL_DIR="$PREFIX/bin"
elif [ -w "/usr/local/bin" ]; then
    INSTALL_DIR="/usr/local/bin"
elif [ "$(id -u)" = "0" ] && [ -d "/usr/local/bin" ]; then
    INSTALL_DIR="/usr/local/bin"
else
    # Scan existing $PATH for any writable user directory
    IFS=':'
    for dir in $PATH; do
        if [ -n "$dir" ] && [ -d "$dir" ] && [ -w "$dir" ] && [ "$dir" != "." ]; then
            case "$dir" in
                */.local/bin|*/bin|/usr/local/bin)
                    INSTALL_DIR="$dir"
                    break
                    ;;
            esac
        fi
    done
    unset IFS
fi

# Fallback: create ~/.local/bin and ensure it gets exported
NEEDS_PATH_EXPORT=0
if [ -z "$INSTALL_DIR" ]; then
    INSTALL_DIR="$HOME/.local/bin"
    mkdir -p "$INSTALL_DIR"
    case ":$PATH:" in
        *":$INSTALL_DIR:"*) ;;
        *) NEEDS_PATH_EXPORT=1 ;;
    esac
fi

DEST="$INSTALL_DIR/$BINARY_NAME"
TMP_DEST="$DEST.tmp.$$"

echo "[*] Downloading fedlite $RELEASE_TAG ($TARGET_ASSET) to $DEST..."
curl -fsSL "$DOWNLOAD_URL" -o "$TMP_DEST"
chmod +x "$TMP_DEST"
mv -f "$TMP_DEST" "$DEST"

# 3. Ensure persistence in current and future sessions
if [ "$NEEDS_PATH_EXPORT" -eq 1 ]; then
    EXPORT_CMD="export PATH=\"$INSTALL_DIR:\$PATH\""
    for rc in "$HOME/.zshrc" "$HOME/.bashrc" "$HOME/.profile"; do
        if [ -f "$rc" ]; then
            if ! grep -q "$INSTALL_DIR" "$rc" 2>/dev/null; then
                printf "\n# Added by fedlite installer\n%s\n" "$EXPORT_CMD" >> "$rc"
            fi
        fi
    done
    # Make available immediately in this subshell/environment
    export PATH="$INSTALL_DIR:$PATH"
fi

echo "[+] Successfully installed fedlite $RELEASE_TAG to: $DEST"
echo "[+] You can now launch it by typing: fedlite"
