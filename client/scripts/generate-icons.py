#!/usr/bin/env python3
"""Generate standard Bryfo application icons across Linux, Windows, macOS, Android, and iOS.

Reads `client/assets/icons/icon.png` (1024x1024 RGBA) and writes:
  - Linux hicolor icon set (16, 24, 32, 48, 64, 128, 256, 512) under `client/linux/icons/`
  - Windows multi-resolution ICO (16..256, BMP DIB for <=64 and PNG for >=128)
  - macOS AppIcon.appiconset PNGs (16..1024)
  - Android mipmap-{mdpi,hdpi,xhdpi,xxhdpi,xxxhdpi}/ic_launcher.png
  - iOS AppIcon.appiconset PNGs
"""
from __future__ import annotations

import io
import os
import struct
import sys
from pathlib import Path
from PIL import Image

ROOT = Path(__file__).resolve().parent.parent
SRC_PNG = ROOT / "assets" / "icons" / "icon.png"


def resize_rgba(img: Image.Image, size: int) -> Image.Image:
    return img.resize((size, size), Image.Resampling.LANCZOS)


def encode_bmp_dib(img: Image.Image) -> bytes:
    """Encode a 32-bit BGRA BMP DIB (without BITMAPFILEHEADER) with AND mask for classic Win32 ICO."""
    w, h = img.size
    rgba = img.convert("RGBA")
    pixels = rgba.tobytes()

    # BITMAPINFOHEADER (40 bytes): height is 2*h (XOR + AND masks)
    header = struct.pack(
        "<IIIHHIIIIII",
        40,          # biSize
        w,           # biWidth
        h * 2,       # biHeight
        1,           # biPlanes
        32,          # biBitCount
        0,           # biCompression (BI_RGB)
        w * h * 4,   # biSizeImage
        0, 0, 0, 0,
    )

    # Bottom-up BGRA scanlines
    xor_rows = bytearray()
    row_stride = w * 4
    for y in range(h - 1, -1, -1):
        row = pixels[y * row_stride : (y + 1) * row_stride]
        for x in range(0, row_stride, 4):
            r, g, b, a = row[x], row[x + 1], row[x + 2], row[x + 3]
            xor_rows.extend((b, g, r, a))

    # 1-bit AND mask (bottom-up, rows padded to 4-byte boundary)
    and_row_bytes = ((w + 31) // 32) * 4
    and_mask = bytearray()
    for y in range(h - 1, -1, -1):
        row_bits = bytearray(and_row_bytes)
        for x in range(w):
            alpha = pixels[(y * w + x) * 4 + 3]
            if alpha == 0:
                row_bits[x // 8] |= 1 << (7 - (x % 8))
        and_mask.extend(row_bits)

    return header + bytes(xor_rows) + bytes(and_mask)


def write_windows_ico(src: Image.Image, dest: Path) -> None:
    sizes = [16, 24, 32, 48, 64, 128, 256]
    frames: list[tuple[int, bytes]] = []
    for sz in sizes:
        im = resize_rgba(src, sz)
        if sz <= 64:
            payload = encode_bmp_dib(im)
        else:
            buf = io.BytesIO()
            im.save(buf, format="PNG", optimize=True)
            payload = buf.getvalue()
        frames.append((sz, payload))

    count = len(frames)
    header = struct.pack("<HHH", 0, 1, count)
    offset = 6 + count * 16
    entries = bytearray()
    body = bytearray()
    for sz, payload in frames:
        dim = 0 if sz >= 256 else sz
        entries.extend(
            struct.pack("<BBBBHHII", dim, dim, 0, 0, 1, 32, len(payload), offset)
        )
        body.extend(payload)
        offset += len(payload)

    dest.parent.mkdir(parents=True, exist_ok=True)
    dest.write_bytes(header + bytes(entries) + bytes(body))


def generate_linux_icons(src: Image.Image) -> None:
    # Standard freedesktop hicolor sizes (max 512x512 so every Linux DE/launcher finds them)
    linux_dir = ROOT / "linux" / "icons"
    linux_dir.mkdir(parents=True, exist_ok=True)
    for sz in [16, 24, 32, 48, 64, 128, 256, 512]:
        out = linux_dir / f"{sz}x{sz}.png"
        resize_rgba(src, sz).save(out, format="PNG", optimize=True)


def generate_macos_icons(src: Image.Image) -> None:
    appicon = ROOT / "macos" / "Runner" / "Assets.xcassets" / "AppIcon.appiconset"
    if not appicon.is_dir():
        return
    mapping = {
        "app_icon_16.png": 16,
        "app_icon_32.png": 32,
        "app_icon_64.png": 64,
        "app_icon_128.png": 128,
        "app_icon_256.png": 256,
        "app_icon_512.png": 512,
        "app_icon_1024.png": 1024,
    }
    for name, sz in mapping.items():
        resize_rgba(src, sz).save(appicon / name, format="PNG", optimize=True)


def generate_android_icons(src: Image.Image) -> None:
    res_dir = ROOT / "android" / "app" / "src" / "main" / "res"
    if not res_dir.is_dir():
        return
    densities = {
        "mipmap-mdpi": 48,
        "mipmap-hdpi": 72,
        "mipmap-xhdpi": 96,
        "mipmap-xxhdpi": 144,
        "mipmap-xxxhdpi": 192,
    }
    for folder, sz in densities.items():
        target_dir = res_dir / folder
        target_dir.mkdir(parents=True, exist_ok=True)
        resize_rgba(src, sz).save(target_dir / "ic_launcher.png", format="PNG", optimize=True)


def generate_ios_icons(src: Image.Image) -> None:
    appicon = ROOT / "ios" / "Runner" / "Assets.xcassets" / "AppIcon.appiconset"
    if not appicon.is_dir():
        return
    mapping = {
        "Icon-App-20x20@1x.png": 20,
        "Icon-App-20x20@2x.png": 40,
        "Icon-App-20x20@3x.png": 60,
        "Icon-App-29x29@1x.png": 29,
        "Icon-App-29x29@2x.png": 58,
        "Icon-App-29x29@3x.png": 87,
        "Icon-App-40x40@1x.png": 40,
        "Icon-App-40x40@2x.png": 80,
        "Icon-App-40x40@3x.png": 120,
        "Icon-App-60x60@2x.png": 120,
        "Icon-App-60x60@3x.png": 180,
        "Icon-App-76x76@1x.png": 76,
        "Icon-App-76x76@2x.png": 152,
        "Icon-App-83.5x83.5@2x.png": 167,
        "Icon-App-1024x1024@1x.png": 1024,
    }
    # iOS App Store icons must be opaque RGB (no alpha channel)
    opaque = Image.new("RGB", src.size, (16, 22, 36))
    opaque.paste(src, mask=src.split()[3])
    for name, sz in mapping.items():
        target = appicon / name
        if target.exists() or name == "Icon-App-1024x1024@1x.png":
            opaque.resize((sz, sz), Image.Resampling.LANCZOS).save(target, format="PNG", optimize=True)


def main() -> int:
    if not SRC_PNG.is_file():
        print(f"ERROR: Missing source icon {SRC_PNG}", file=sys.stderr)
        return 1
    src = Image.open(SRC_PNG).convert("RGBA")
    generate_linux_icons(src)
    write_windows_ico(src, ROOT / "windows" / "runner" / "resources" / "app_icon.ico")
    generate_macos_icons(src)
    generate_android_icons(src)
    generate_ios_icons(src)
    print("Generated standard icons across Linux (16..512), Windows (.ico), macOS, Android, and iOS.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
