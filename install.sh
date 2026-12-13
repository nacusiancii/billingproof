#!/usr/bin/env sh
set -eu

REPO="${BILLINGPROOF_REPO:-nacusiancii/billingproof}"
VERSION="${BILLINGPROOF_VERSION:-latest}"
INSTALL_DIR="${BILLINGPROOF_INSTALL_DIR:-$HOME/.local/bin}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$OS" in
  linux) OS="linux" ;;
  darwin) OS="darwin" ;;
  *)
    echo "Unsupported OS: $OS (download Windows binary from GitHub Releases)" >&2
    exit 1
    ;;
esac

case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *)
    echo "Unsupported architecture: $ARCH" >&2
    exit 1
    ;;
esac

ASSET="billingproof-${OS}-${ARCH}"
if [ -n "${BILLINGPROOF_DOWNLOAD_BASE:-}" ]; then
  BASE_URL="$BILLINGPROOF_DOWNLOAD_BASE"
elif [ "$VERSION" = "latest" ]; then
  BASE_URL="https://github.com/${REPO}/releases/latest/download"
else
  BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

NAME="${BILLINGPROOF_NAME:-}"
API_KEY="${BILLINGPROOF_API_KEY:-}"
SERVICE_URL="${BILLINGPROOF_SERVICE_URL:-https://billingproof-service-development.up.railway.app}"

case "$API_KEY" in
  ""|bp_key_*) ;;
  *) echo "BILLINGPROOF_API_KEY must start with bp_key_" >&2; exit 1 ;;
esac
case "$API_KEY$SERVICE_URL" in
  *[!A-Za-z0-9_:/.-]*) echo "Unexpected characters in BILLINGPROOF_API_KEY or BILLINGPROOF_SERVICE_URL" >&2; exit 1 ;;
esac

# Writes ~/.billingproof/config.json so the CLI and MCP server use this account.
write_config() {
  [ -n "$API_KEY" ] || return 0
  CONFIG="${BILLINGPROOF_CONFIG:-$HOME/.billingproof/config.json}"
  mkdir -p "$(dirname "$CONFIG")"
  ( umask 077; printf '{"serviceUrl":"%s","apiKey":"%s"}\n' "$SERVICE_URL" "$API_KEY" > "$CONFIG" )
  echo "Linked to your BillingProof account (${CONFIG})"
}

greet() {
  if [ -n "$NAME" ]; then echo "Welcome, ${NAME}."; fi
  write_config
  echo "Next: claude mcp add billingproof -- billingproof mcp"
}

echo "Downloading ${ASSET} from ${BASE_URL}..."
if ! curl -fsSL "${BASE_URL}/${ASSET}" -o "${TMP_DIR}/${ASSET}" 2>/dev/null; then
  # No published release yet: build from source when Go is available.
  if command -v go >/dev/null 2>&1; then
    echo "No release binary found; installing from source with go install..."
    mkdir -p "$INSTALL_DIR"
    GOBIN="$INSTALL_DIR" go install "github.com/${REPO}/cmd/billingproof@latest"
    echo "Installed billingproof to ${INSTALL_DIR}/billingproof"
    greet
    exit 0
  fi
  echo "Could not download ${ASSET}. Install Go and run: go install github.com/${REPO}/cmd/billingproof@latest" >&2
  exit 1
fi
curl -fsSL "${BASE_URL}/SHA256SUMS" -o "${TMP_DIR}/SHA256SUMS"

EXPECTED="$(awk -v asset="${ASSET}" '$2 == asset { print $1; exit }' "${TMP_DIR}/SHA256SUMS")"
if [ -z "$EXPECTED" ]; then
  echo "Checksum entry for ${ASSET} not found in SHA256SUMS" >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL="$(sha256sum "${TMP_DIR}/${ASSET}" | awk '{print $1}')"
elif command -v shasum >/dev/null 2>&1; then
  ACTUAL="$(shasum -a 256 "${TMP_DIR}/${ASSET}" | awk '{print $1}')"
else
  echo "Neither sha256sum nor shasum found; cannot verify download." >&2
  exit 1
fi

if [ "$EXPECTED" != "$ACTUAL" ]; then
  echo "Checksum mismatch for ${ASSET}: expected ${EXPECTED}, got ${ACTUAL}" >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR"
chmod +x "${TMP_DIR}/${ASSET}"
mv "${TMP_DIR}/${ASSET}" "${INSTALL_DIR}/billingproof"

echo "Installed billingproof to ${INSTALL_DIR}/billingproof"
case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *) echo "Add ${INSTALL_DIR} to your PATH to run 'billingproof' directly." ;;
esac
greet
