#!/usr/bin/env python3
"""Write obserp icons from the masters in this directory.

obserp-icon.png is the 1024x1024 eye mark on navy #0B1222, opaque, for iOS
(and any platform that masks the icon itself).
obserp-mark.png is the same mark with a transparent exterior, for in-page use
and as the glyph composited into the desktop icon.
obserp-wordmark.png is the horizontal lockup on navy. Its lettering is cream,
so it always keeps the navy plate: never place a transparent lockup on a
light background.

Desktop icons follow Apple's 1024 macOS icon grid: transparent canvas, a navy
squircle (824x824 body, 100px margin, continuous corners) and the mark
centered at 70% of the tile. render.py writes packaging/brand/obserp-desktop-icon.png
and derives icns, ico, Linux, and the desktop window icon from it.

Run this after changing a master. It fetches nothing. After it writes
packaging/windows/icon.ico, rebuild
obserp/cmd/obserp/rsrc_windows_amd64.syso from that ico.
"""

from __future__ import annotations

import io
import struct
import sys
import tempfile
from pathlib import Path

from PIL import Image, ImageFilter

ROOT = Path(__file__).resolve().parents[2]
BRAND = Path(__file__).resolve().parent
IOS = ROOT / "mobile/ios/Runner/Assets.xcassets"
LANCZOS = Image.Resampling.LANCZOS
NAVY = "#0B1222"
NAVY_RGBA = (0x0B, 0x12, 0x22, 255)
CANVAS = 1024
BODY = 824
MARGIN = (CANVAS - BODY) // 2  # 100
SQUIRCLE_N = 5.0
MARK_RATIO = 0.70
SHADOW_OFFSET = (0, 8)
SHADOW_BLUR = 18
SHADOW_ALPHA = 64
ICO_SIZES = (16, 32, 48, 64, 128, 256)
ICONSET_SIZES = {
    "icon_16x16.png": 16,
    "icon_16x16@2x.png": 32,
    "icon_32x32.png": 32,
    "icon_32x32@2x.png": 64,
    "icon_128x128.png": 128,
    "icon_128x128@2x.png": 256,
    "icon_256x256.png": 256,
    "icon_256x256@2x.png": 512,
    "icon_512x512.png": 512,
    "icon_512x512@2x.png": 1024,
}


def save_png(image, path, size):
    path.parent.mkdir(parents=True, exist_ok=True)
    image.resize((size, size), LANCZOS).save(path, format="PNG")


def superellipse_mask(size, n=SQUIRCLE_N, supersample=4):
    """Antialiased superellipse (n=5 ≈ Apple continuous corners / ~185px radius on 824)."""
    hi = size * supersample
    try:
        import numpy as np

        yy, xx = np.ogrid[0:hi, 0:hi]
        c = (hi - 1) / 2.0
        r = hi / 2.0
        rn = (np.abs((xx - c) / r) ** n + np.abs((yy - c) / r) ** n) ** (1.0 / n)
        band = 1.0 / size
        alpha = np.clip((1.0 - rn) / band + 0.5, 0.0, 1.0)
        hi_img = Image.fromarray((alpha * 255.0).astype("uint8"), "L")
    except ImportError:
        pixels = bytearray(hi * hi)
        c = (hi - 1) / 2.0
        r = hi / 2.0
        band = 1.0 / size
        inv = 1.0 / r
        for y in range(hi):
            yn = abs((y - c) * inv) ** n
            row = y * hi
            for x in range(hi):
                rn = (abs((x - c) * inv) ** n + yn) ** (1.0 / n)
                a = (1.0 - rn) / band + 0.5
                if a <= 0:
                    continue
                if a >= 1:
                    pixels[row + x] = 255
                else:
                    pixels[row + x] = int(a * 255.0)
        hi_img = Image.frombytes("L", (hi, hi), bytes(pixels))
    return hi_img.resize((size, size), LANCZOS)


def make_desktop_icon(mark):
    mark = mark.convert("RGBA")
    bbox = mark.split()[-1].getbbox()
    if not bbox:
        sys.exit("obserp-mark.png is empty")
    cropped = mark.crop(bbox)
    target = int(round(BODY * MARK_RATIO))
    w, h = cropped.size
    if w >= h:
        nw, nh = target, max(1, int(round(target * h / w)))
    else:
        nh, nw = target, max(1, int(round(target * w / h)))
    glyph = cropped.resize((nw, nh), LANCZOS)

    mask = superellipse_mask(BODY)
    tile = Image.new("RGBA", (BODY, BODY), (0, 0, 0, 0))
    tile.paste(Image.new("RGBA", (BODY, BODY), NAVY_RGBA), (0, 0), mask)
    tile.alpha_composite(glyph, ((BODY - nw) // 2, (BODY - nh) // 2))
    # Keep any glyph coverage inside the squircle.
    tile.putalpha(Image.composite(tile.split()[-1], mask, mask))

    canvas = Image.new("RGBA", (CANVAS, CANVAS), (0, 0, 0, 0))
    shadow_tile = Image.new("RGBA", (BODY, BODY), (0, 0, 0, 0))
    shadow_tile.putalpha(mask.point(lambda a: a * SHADOW_ALPHA // 255))
    shadow = Image.new("RGBA", (CANVAS, CANVAS), (0, 0, 0, 0))
    shadow.paste(
        shadow_tile,
        (MARGIN + SHADOW_OFFSET[0], MARGIN + SHADOW_OFFSET[1]),
        shadow_tile,
    )
    canvas.alpha_composite(shadow.filter(ImageFilter.GaussianBlur(SHADOW_BLUR)))
    canvas.alpha_composite(tile, (MARGIN, MARGIN))
    return canvas


def save_ico_rgba(path, image, sizes=ICO_SIZES):
    """Write an ICO whose entries are 32-bit RGBA PNGs (Next/Windows both accept this)."""
    frames = []
    for s in sizes:
        buf = io.BytesIO()
        image.resize((s, s), LANCZOS).convert("RGBA").save(buf, format="PNG")
        frames.append((s, buf.getvalue()))
    offset = 6 + 16 * len(frames)
    out = bytearray(struct.pack("<HHH", 0, 1, len(frames)))
    payloads = bytearray()
    for s, data in frames:
        w = 0 if s >= 256 else s
        out += struct.pack("<BBBBHHII", w, w, 0, 0, 1, 32, len(data), offset)
        offset += len(data)
        payloads += data
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(bytes(out) + bytes(payloads))


def save_icns(path, image):
    """Build a macOS .icns via iconutil from the 1024 desktop master."""
    import shutil
    import subprocess

    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = Path(tempfile.mkdtemp(prefix="obserp-iconset-"))
    iconset = tmp / "icon.iconset"
    iconset.mkdir()
    try:
        for name, size in ICONSET_SIZES.items():
            image.resize((size, size), LANCZOS).save(iconset / name, format="PNG")
        dest = tmp / "icon.icns"
        subprocess.run(["iconutil", "-c", "icns", "-o", str(dest), str(iconset)], check=True)
        shutil.copyfile(dest, path)
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def main():
    icon = Image.open(BRAND / "obserp-icon.png").convert("RGB")
    mark = Image.open(BRAND / "obserp-mark.png").convert("RGBA")
    for name, image in [("obserp-icon.png", icon), ("obserp-mark.png", mark)]:
        if image.size != (1024, 1024):
            sys.exit("%s is %s, expected 1024x1024" % (name, image.size))
    wordmark = Image.open(BRAND / "obserp-wordmark.png").convert("RGB")

    desktop = make_desktop_icon(mark)
    desktop.save(BRAND / "obserp-desktop-icon.png", format="PNG")

    save_icns(ROOT / "packaging/macos/icon.icns", desktop)
    save_ico_rgba(ROOT / "packaging/windows/icon.ico", desktop)
    save_png(desktop, ROOT / "packaging/linux/obserp.png", 512)
    save_png(desktop, ROOT / "obserp/cmd/obserp/icon.png", 256)

    # In-page marks: transparent exterior, sits on any surface.
    for path, size in [
        ("site/assets/brandmark.png", 512),
        ("ui/public/icon.png", 512),
        ("obserp/cmd/obserp/frontend/dist/brandmark.png", 256),
        ("mobile/assets/brandmark.png", 256),
    ]:
        save_png(mark, ROOT / path, size)

    # iOS masks icons itself and rejects alpha: keep the full-bleed opaque square.
    for old in sorted((IOS / "AppIcon.appiconset").glob("*.png")) + sorted(
        (IOS / "LaunchImage.imageset").glob("*.png")
    ):
        save_png(icon, old, Image.open(old).size[0])

    wordmark.save(ROOT / "site/assets/wordmark.png", format="PNG")
    og = Image.new("RGB", (1200, 630), NAVY)
    lockup = wordmark.resize((900, round(900 * wordmark.height / wordmark.width)), LANCZOS)
    og.paste(lockup, ((1200 - lockup.width) // 2, (630 - lockup.height) // 2))
    og.save(ROOT / "site/assets/og.png", format="PNG")
    print("wrote obserp icons")


if __name__ == "__main__":
    main()
