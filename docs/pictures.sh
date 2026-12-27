#!/bin/sh
# Draws docs/img/cards-*.png again after a change of the cards. Needs Go and Chrome (CHROME=<binary>).
set -eu
cd "$(dirname "$0")/.."
chrome="${CHROME:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp docs/img/horizon.svg "$tmp/"
HORIZON_PICTURES="$tmp" go test -count=1 -run TestPictures . >&2
for size in en:1130 ru:1130; do
  lang=${size%:*}
  "$chrome" --headless --disable-gpu --hide-scrollbars --user-data-dir="$tmp/profile" --force-device-scale-factor=2 \
    --window-size=640,"${size#*:}" --screenshot="$PWD/docs/img/cards-$lang.png" "file://$tmp/cards-$lang.html" 2>/dev/null
done
