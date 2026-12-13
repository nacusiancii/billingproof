#!/usr/bin/env bash
# With a dist directory, test the candidate offline. Otherwise fetch the published installer.
set -euo pipefail
version=$1
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export BILLINGPROOF_INSTALL_DIR="$tmp/bin" BILLINGPROOF_VERSION="$version"
if [[ $# == 2 ]]; then
  (cd "$2" && sha256sum -c SHA256SUMS)
  export BILLINGPROOF_DOWNLOAD_BASE="file://$(realpath "$2")"
  sh "$2/install.sh"
else
  url="https://github.com/$GITHUB_REPOSITORY/releases/download/$version"
  curl -fsSL --retry 3 --retry-all-errors "$url/install.sh" -o "$tmp/install.sh"
  BILLINGPROOF_REPO="$GITHUB_REPOSITORY" sh "$tmp/install.sh"
fi

bin="$BILLINGPROOF_INSTALL_DIR/billingproof"
[[ $("$bin" version) == "billingproof $version" ]]
echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}' |
  "$bin" mcp --local | jq -e --arg version "$version" '.result.serverInfo.version == $version'
