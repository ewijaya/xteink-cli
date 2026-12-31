#!/usr/bin/env sh
set -eu

REPO="ewijaya/xteink-cli"
BIN="xteink"
INSTALL_DIR="${INSTALL_DIR:-/usr/local/bin}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$OS" in
  darwin|linux) ;;
  *) echo "Unsupported OS: $OS" >&2; exit 1 ;;
esac

case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

VERSION="${VERSION:-$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name": *"v\{0,1\}\([^"]*\)".*/\1/p' | head -n 1)}"
if [ -z "$VERSION" ]; then
  echo "Failed to resolve latest release version for ${REPO}." >&2
  echo "You can also install from source with: go install github.com/${REPO}/cmd/xteink@latest" >&2
  exit 1
fi

ARCHIVE="${BIN}_${VERSION}_${OS}_${ARCH}.tar.gz"
URL="https://github.com/${REPO}/releases/download/v${VERSION}/${ARCHIVE}"

TMPDIR="$(mktemp -d)"
trap 'rm -rf "$TMPDIR"' EXIT

echo "Downloading ${URL}..."
curl -fsSL "$URL" -o "${TMPDIR}/${ARCHIVE}"
tar -xzf "${TMPDIR}/${ARCHIVE}" -C "$TMPDIR"

if [ -w "$INSTALL_DIR" ]; then
  install -m 0755 "${TMPDIR}/${BIN}" "${INSTALL_DIR}/${BIN}"
else
  sudo install -m 0755 "${TMPDIR}/${BIN}" "${INSTALL_DIR}/${BIN}"
fi

echo "Installed ${BIN} v${VERSION} to ${INSTALL_DIR}/${BIN}"
"${INSTALL_DIR}/${BIN}" version
