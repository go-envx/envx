#!/usr/bin/env bash
set -euo pipefail

REPO="go-envx/envx"
INSTALL_DIR="${ENVX_INSTALL_DIR:-$HOME/.local/bin}"
TMPDIR_WORK=""

fail() {
  echo "Error: $*" >&2
  exit 1
}

detect_os() {
  case "$(uname -s)" in
    Linux) echo "linux" ;;
    Darwin) echo "darwin" ;;
    *) fail "Unsupported operating system: $(uname -s). Use Windows PowerShell installer or download from https://github.com/${REPO}/releases." ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64 | amd64) echo "amd64" ;;
    arm64 | aarch64) echo "arm64" ;;
    *) fail "Unsupported architecture: $(uname -m)." ;;
  esac
}

resolve_tag() {
  if [ -n "${ENVX_VERSION:-}" ]; then
    echo "v${ENVX_VERSION#v}"
    return
  fi

  local effective_url
  effective_url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/${REPO}/releases/latest")" ||
    fail "Failed to resolve latest release from GitHub."

  local tag="${effective_url##*/tag/}"
  if [ -z "$tag" ] || [ "$tag" = "$effective_url" ] || [[ "$tag" != v* ]]; then
    fail "Could not determine latest release tag from URL: ${effective_url}"
  fi
  echo "$tag"
}

sha256_file() {
  local file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{ print $1 }'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{ print $1 }'
  else
    fail "Neither sha256sum nor shasum is installed; cannot verify download checksum."
  fi
}

main() {
  command -v curl >/dev/null 2>&1 || fail "curl is required."
  command -v tar >/dev/null 2>&1 || fail "tar is required."

  local os arch tag version archive base_url expected actual
  os="$(detect_os)"
  arch="$(detect_arch)"
  tag="$(resolve_tag)"
  version="${tag#v}"
  archive="envx_${version}_${os}_${arch}.tar.gz"
  base_url="https://github.com/${REPO}/releases/download/${tag}"

  TMPDIR_WORK="$(mktemp -d)"
  trap 'rm -rf "${TMPDIR_WORK:-}"' EXIT

  echo "Downloading envx ${tag} (${os}/${arch})..."
  curl -fsSL "${base_url}/${archive}" -o "${TMPDIR_WORK}/${archive}"
  curl -fsSL "${base_url}/checksums.txt" -o "${TMPDIR_WORK}/checksums.txt"

  expected="$(awk -v f="$archive" '$2 == f { print $1 }' "${TMPDIR_WORK}/checksums.txt" | tr -d '\r')"
  if [ -z "$expected" ]; then
    fail "Checksum entry for ${archive} not found in checksums.txt."
  fi

  actual="$(sha256_file "${TMPDIR_WORK}/${archive}")"
  if [ "$expected" != "$actual" ]; then
    fail "Checksum verification failed for ${archive} (expected ${expected}, got ${actual})."
  fi

  tar -xzf "${TMPDIR_WORK}/${archive}" -C "$TMPDIR_WORK" envx
  mkdir -p "$INSTALL_DIR"
  if command -v install >/dev/null 2>&1; then
    install -m 755 "${TMPDIR_WORK}/envx" "${INSTALL_DIR}/envx"
  else
    cp "${TMPDIR_WORK}/envx" "${INSTALL_DIR}/envx"
    chmod +x "${INSTALL_DIR}/envx"
  fi

  echo "Installed envx ${tag} to ${INSTALL_DIR}/envx"
  if [[ ":${PATH}:" != *":${INSTALL_DIR}:"* ]]; then
    echo "Add ${INSTALL_DIR} to your PATH to run 'envx' from anywhere:"
    echo "  export PATH=\"${INSTALL_DIR}:\$PATH\""
  fi
}

main "$@"
