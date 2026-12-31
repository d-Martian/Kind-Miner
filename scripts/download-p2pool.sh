#!/usr/bin/env bash
# Downloads pre-built p2pool binaries for each target platform.
set -euo pipefail

P2POOL_VERSION="4.19"
GITHUB="https://github.com/SChernykh/p2pool/releases/download/v${P2POOL_VERSION}"
DIST="$(dirname "$0")/../dist"

declare -A URLS=(
  ["linux-amd64"]="${GITHUB}/p2pool-v${P2POOL_VERSION}-linux-x64.tar.gz"
  ["linux-arm64"]="${GITHUB}/p2pool-v${P2POOL_VERSION}-linux-aarch64.tar.gz"
  ["darwin-amd64"]="${GITHUB}/p2pool-v${P2POOL_VERSION}-macos-x64.tar.gz"
  ["darwin-arm64"]="${GITHUB}/p2pool-v${P2POOL_VERSION}-macos-aarch64.tar.gz"
  ["windows-amd64"]="${GITHUB}/p2pool-v${P2POOL_VERSION}-windows-x64.zip"
)

# SHA256 checksums for v4.19 — update when bumping P2POOL_VERSION.
# Kept in sync with internal/autoinstall/deps.json (the runtime pin manifest).
declare -A SUMS=(
  ["linux-amd64"]="c42ba92288309cf322b48febdd0db2f97ba322d460ef778907fb0f5dc809c91c"
  ["linux-arm64"]="38dc6522a020edd22aed9c101739070fcb14b6248aa78ac1fc054321a8be5e0e"
  ["darwin-amd64"]="167da66abe1936629877161292efd02c74e3cea1ae1090a0f4e1064e79a1d1bf"
  ["darwin-arm64"]="13b7562d8829b6b30d5f6ed12be082917e954c0eb3553c4dfe9d5671246bd4b0"
  ["windows-amd64"]="40209048731c6cbb9aa5ff699e4648ad541b361f0fab93ba148f7692a9ef7e52"
)

download_and_extract() {
  local platform="$1"
  local url="${URLS[$platform]}"
  local expected="${SUMS[$platform]}"
  local dest="${DIST}/${platform}/bin"
  mkdir -p "$dest"

  echo "→ Downloading p2pool ${P2POOL_VERSION} for ${platform}…"
  local archive
  archive=$(mktemp)
  curl -fsSL "$url" -o "$archive"

  if [[ "$expected" != PLACEHOLDER* ]]; then
    local actual
    actual=$(sha256sum "$archive" | awk '{print $1}')
    if [[ "$actual" != "$expected" ]]; then
      echo "ERROR: SHA256 mismatch for ${platform}" >&2
      rm "$archive"
      exit 1
    fi
    echo "  ✓ checksum OK"
  else
    echo "  ⚠ checksum not pinned — skipping verification"
  fi

  if [[ "$url" == *.zip ]]; then
    unzip -jo "$archive" "*/p2pool.exe" -d "$dest"
  else
    tar -xzf "$archive" --strip-components=1 -C "$dest" --wildcards "*/p2pool"
  fi
  rm "$archive"
  chmod +x "${dest}"/p2pool* 2>/dev/null || true
  echo "  → saved to ${dest}"
}

for platform in "${!URLS[@]}"; do
  download_and_extract "$platform"
done

echo "Done. p2pool binaries are in dist/<platform>/bin/."
