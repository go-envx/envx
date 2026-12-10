#!/bin/sh
# Installs envx on macOS and Linux from its GitHub Releases:
#
#   curl -fsSL https://go-envx.github.io/envx/install.sh | sh
#
# Pass a version to install that release instead of the latest:
#
#   curl -fsSL https://go-envx.github.io/envx/install.sh | sh -s -- 2.0.1
#
# Environment variables:
#   ENVX_VERSION      Version to install (default: latest)
#   ENVX_INSTALL_DIR  Directory to install envx into (default: ~/.local/bin)
#   ENVX_DOWNLOAD_URL Where to download the archives from instead of the
#                     release (for testing a local build; needs a version)
#
# Running it again updates envx in place.

set -eu

REPO="go-envx/envx"

say() {
  printf '%s\n' "$*"
}

fail() {
  printf 'envx install: %s\n' "$*" >&2
  exit 1
}

has() {
  command -v "$1" > /dev/null 2>&1
}

# download URL FILE
download() {
  if has curl; then
    curl -fsSL --retry 3 -o "$2" "$1"
  elif has wget; then
    wget -q -O "$2" "$1"
  else
    fail "curl or wget is required"
  fi
}

# Resolves "latest" by following GitHub's redirect from releases/latest to the
# release's tag page, which avoids the API's rate limits.
latest_version() {
  if has curl; then
    url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' \
      "https://github.com/${REPO}/releases/latest")" || url=""
  else
    url="$(wget -S --spider "https://github.com/${REPO}/releases/latest" 2>&1 |
      sed -n 's/^ *[Ll]ocation: *\([^ ]*\).*/\1/p' | tail -n 1 | tr -d '\r')" || url=""
  fi
  case "$url" in
    */releases/tag/v*) printf '%s' "${url##*/tag/v}" ;;
    *) fail "could not find the latest release of ${REPO}" ;;
  esac
}

detect_os() {
  case "$(uname -s)" in
    Linux) printf 'linux' ;;
    Darwin) printf 'darwin' ;;
    MINGW* | MSYS* | CYGWIN*)
      fail "on Windows, use install.ps1 instead: see https://go-envx.github.io/envx/guide/installation/"
      ;;
    *) fail "unsupported operating system: $(uname -s)" ;;
  esac
}

detect_arch() {
  arch="$(uname -m)"
  # An x86_64 shell on Apple silicon runs under Rosetta; the native build is
  # the better fit.
  if [ "$arch" = "x86_64" ] && [ "$(uname -s)" = "Darwin" ] &&
    [ "$(sysctl -n sysctl.proc_translated 2> /dev/null)" = "1" ]; then
    arch="arm64"
  fi
  case "$arch" in
    x86_64 | amd64) printf 'amd64' ;;
    aarch64 | arm64) printf 'arm64' ;;
    *) fail "unsupported architecture: ${arch}" ;;
  esac
}

sha256() {
  if has sha256sum; then
    sha256sum "$1" | awk '{print $1}'
  elif has shasum; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    fail "sha256sum or shasum is required to verify the download"
  fi
}

main() {
  version="${1:-${ENVX_VERSION:-latest}}"
  install_dir="${ENVX_INSTALL_DIR:-${HOME}/.local/bin}"

  os="$(detect_os)"
  arch="$(detect_arch)"
  if [ "$version" = "latest" ]; then
    [ -z "${ENVX_DOWNLOAD_URL:-}" ] ||
      fail "ENVX_DOWNLOAD_URL needs a version, not latest"
    version="$(latest_version)"
  fi
  version="${version#v}"
  case "$version" in
    "" | *[!A-Za-z0-9.+-]*) fail "invalid version: ${version}" ;;
  esac

  archive="envx_${version}_${os}_${arch}.tar.gz"
  base_url="${ENVX_DOWNLOAD_URL:-https://github.com/${REPO}/releases/download/v${version}}"

  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT INT TERM

  say "Downloading envx ${version} (${os}/${arch})..."
  download "${base_url}/${archive}" "${tmp}/${archive}" ||
    fail "could not download ${base_url}/${archive}"
  download "${base_url}/checksums.txt" "${tmp}/checksums.txt" ||
    fail "could not download ${base_url}/checksums.txt"

  expected="$(awk -v f="$archive" '$2 == f { print $1 }' "${tmp}/checksums.txt" | tr -d '\r')"
  [ -n "$expected" ] || fail "no checksum for ${archive} in checksums.txt"
  actual="$(sha256 "${tmp}/${archive}")"
  [ "$expected" = "$actual" ] ||
    fail "checksum mismatch for ${archive} (expected ${expected}, got ${actual})"

  tar -xzf "${tmp}/${archive}" -C "$tmp" envx
  mkdir -p "$install_dir"
  # Install through a temporary name and rename, so a running envx is
  # replaced rather than overwritten mid-run.
  cp "${tmp}/envx" "${install_dir}/.envx.new"
  chmod 0755 "${install_dir}/.envx.new"
  mv -f "${install_dir}/.envx.new" "${install_dir}/envx"

  say "Installed envx v${version} to ${install_dir}/envx"

  case ":${PATH}:" in
    *":${install_dir}:"*) ;;
    *)
      say ""
      say "${install_dir} is not on your PATH. To add it, put this line in your"
      say "shell startup file (such as ~/.bashrc or ~/.zshrc), then open a new shell:"
      say ""
      say "  export PATH=\"${install_dir}:\$PATH\""
      ;;
  esac
}

# Everything runs from here, so a partly downloaded script does nothing.
main "$@"
