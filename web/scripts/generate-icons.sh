#!/bin/sh
# Regenerate the committed PWA icons from the SVG sources (requires rsvg-convert and magick).
# public/favicon.svg: rounded "any" icon; icons/voices-icon-full.svg: opaque full-bleed icon whose
# mark stays inside the maskable safe zone (centre circle, radius 40%).
set -eu
cd "$(dirname "$0")/.."
any=public/favicon.svg
full=icons/voices-icon-full.svg
out=public/icons
mkdir -p "$out"
rsvg-convert -w 192 -h 192 "$any" -o "$out/icon-192.png"
rsvg-convert -w 512 -h 512 "$any" -o "$out/icon-512.png"
rsvg-convert -w 512 -h 512 "$full" -o "$out/icon-maskable-512.png"
rsvg-convert -w 180 -h 180 "$full" | magick - -background '#0a0a0a' -alpha remove -alpha off public/apple-touch-icon.png
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for size in 16 32 48; do rsvg-convert -w "$size" -h "$size" "$any" -o "$tmp/$size.png"; done
magick "$tmp/16.png" "$tmp/32.png" "$tmp/48.png" public/favicon.ico
