#!/bin/bash
# Native macOS build with the matching release UI. No system installation.
set -eu
umask 077
mkdir -p .local
cd .local
version=v4.39.28
work=$(mktemp -d "$PWD/build-authelia.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
git clone --depth 1 --branch "$version" https://github.com/authelia/authelia.git "$work/src"
test "$(git -C "$work/src" rev-parse HEAD)" = 8da42b2348b0351c6284a2940a9c5eec3d4cd3fd
curl -fsSL --retry 2 "https://github.com/authelia/authelia/releases/download/$version/authelia-$version-public_html.tar.gz" -o "$work/web.tar.gz"
echo "2009c5f499f92179c0b4c8a3185a8bc4f3e1666d169818d382242103c09a380f  $work/web.tar.gz" | shasum -a 256 -c -
tar xzf "$work/web.tar.gz" -C "$work/src/internal/server"
(cd "$work/src" && GOMAXPROCS=3 go build -o "$work/authelia" ./cmd/authelia)
mv "$work/authelia" ./authelia
