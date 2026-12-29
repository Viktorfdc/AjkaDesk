#!/bin/bash
# Okno technika: FDC-Technik.exe (Windows x64) a FDC Technik.app (Mac, Apple aj Intel). bash zostav.sh KAM ; treba go, go-winres, python3 s pillow
set -euo pipefail
T="$(cd "$(dirname "$0")" && pwd)"; mkdir -p "$1"; K="$(cd "$1" && pwd)"; cd "$T/.."
P="$(mktemp -d)"; trap 'rm -rf "$P" rsrc_windows_*.syso' EXIT
python3 "$T/../../../uprava/ikony.py" "$T/../../../uprava/obrazky/ajka.jpg" "$P" C9A84C 0F1B2D
python3 -c 'import sys; from PIL import Image; Image.open(sys.argv[1] + "/icon.png").resize((1024, 1024), 1).save(sys.argv[1] + "/ikona.icns")' "$P"
go-winres simply --icon "$P/icon.ico" --manifest gui --product-name "FDC Technik" --file-description "FDC Technik" --product-version 1.0.0.0 --file-version 1.0.0.0 --arch amd64
F=(-trimpath -buildvcs=false); export CGO_ENABLED=0
GOOS=windows GOARCH=amd64 go build "${F[@]}" -ldflags="-s -w -H=windowsgui" -o "$K/FDC-Technik.exe" .
A="$P/FDC Technik.app"; mkdir -p "$A/Contents/MacOS" "$A/Contents/Resources"
cp balik/Info.plist "$A/Contents/"; cp "$P/ikona.icns" "$A/Contents/Resources/"
for a in arm64 amd64; do GOOS=darwin GOARCH=$a go build "${F[@]}" -ldflags="-s -w" -o "$P/$a" .; done
python3 - "$P" "$A/Contents/MacOS/FDC Technik" <<'P'
# univerzálny súbor Mach-O bez nástrojov Apple
import struct, sys, os
c = [(0x0100000C, 0, "arm64"), (0x01000007, 3, "amd64")]; d = [open(sys.argv[1] + "/" + x[2], "rb").read() for x in c]
o, h, t = 1 << 14, struct.pack(">II", 0xCAFEBABE, 2), b""
for (cpu, sub, _), b in zip(c, d):
    h += struct.pack(">5I", cpu, sub, o, len(b), 14); t = t.ljust(o - (1 << 14), b"\0") + b; o = (o + len(b) + (1 << 14) - 1) & ~((1 << 14) - 1)
open(sys.argv[2], "wb").write(h.ljust(1 << 14, b"\0") + t); os.chmod(sys.argv[2], 0o755)
P
rm -f "$K/FDC-Technik-Mac.zip" "$K/FDC-Technik-Windows.zip"
(cd "$P" && zip -qry "$K/FDC-Technik-Mac.zip" "FDC Technik.app"); (cd "$K" && zip -q FDC-Technik-Windows.zip FDC-Technik.exe && rm FDC-Technik.exe)
