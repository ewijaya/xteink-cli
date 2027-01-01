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

# Verify the archive against the release's checksums.txt before installing.
curl -fsSL "https://github.com/${REPO}/releases/download/v${VERSION}/checksums.txt" -o "${TMPDIR}/checksums.txt"
EXPECTED="$(awk -v f="$ARCHIVE" '$2 == f { print $1 }' "${TMPDIR}/checksums.txt")"
if [ -z "$EXPECTED" ]; then
  echo "No checksum for ${ARCHIVE} in checksums.txt; refusing to install." >&2
  exit 1
fi
if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL="$(sha256sum "${TMPDIR}/${ARCHIVE}" | awk '{ print $1 }')"
elif command -v shasum >/dev/null 2>&1; then
  ACTUAL="$(shasum -a 256 "${TMPDIR}/${ARCHIVE}" | awk '{ print $1 }')"
else
  echo "Neither sha256sum nor shasum found; cannot verify download. Refusing to install." >&2
  exit 1
fi
if [ "$ACTUAL" != "$EXPECTED" ]; then
  echo "Checksum mismatch for ${ARCHIVE} (expected ${EXPECTED}, got ${ACTUAL}); refusing to install." >&2
  exit 1
fi
echo "Checksum verified."

tar -xzf "${TMPDIR}/${ARCHIVE}" -C "$TMPDIR"

if [ -w "$INSTALL_DIR" ]; then
  install -m 0755 "${TMPDIR}/${BIN}" "${INSTALL_DIR}/${BIN}"
else
  sudo install -m 0755 "${TMPDIR}/${BIN}" "${INSTALL_DIR}/${BIN}"
fi

echo "Installed ${BIN} v${VERSION} to ${INSTALL_DIR}/${BIN}"
"${INSTALL_DIR}/${BIN}" version
