"""Check the rendered macOS assets with Pillow and Apple's iconutil."""

import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from PIL import Image

import render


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


class MacOSIconTests(unittest.TestCase):
    def assert_rounded(self, image):
        alpha = image.convert("RGBA").getchannel("A")
        size = image.width
        self.assertEqual(image.size, (size, size))
        for x, y in ((0, 0), (size - 1, 0), (0, size - 1), (size - 1, size - 1)):
            self.assertEqual(alpha.getpixel((x, y)), 0, "corners must be transparent")
        for edge in ((0, 0, size, 1), (0, size - 1, size, size),
                     (0, 0, 1, size), (size - 1, 0, size, size)):
            self.assertLessEqual(alpha.crop(edge).getextrema()[1], 2, "keep exterior padding")
        inset = int(size * 0.11)
        for x, y in ((inset, inset), (size - 1 - inset, inset),
                     (inset, size - 1 - inset), (size - 1 - inset, size - 1 - inset)):
            self.assertLess(alpha.getpixel((x, y)), 64,
                            "the padded tile must have rounded corners")
        self.assertEqual(alpha.getpixel((size // 2, size // 2)), 255)
        self.assertEqual(alpha.getpixel((size // 2, size // 4)), 255)

    def test_master_matches_renderer_without_changing_the_eye(self):
        with Image.open(render.BRAND / "obserp-mark.png") as mark:
            generated = render.make_desktop_icon(mark)
        with Image.open(render.BRAND / "obserp-desktop-icon.png") as master:
            self.assertEqual(master.size, (1024, 1024))
            self.assertEqual(generated.tobytes(), master.convert("RGBA").tobytes())
            self.assert_rounded(master)

    def test_shape_check_rejects_full_bleed_and_square_tiles(self):
        with Image.open(render.BRAND / "obserp-icon.png") as full_bleed:
            with self.assertRaises(AssertionError):
                self.assert_rounded(full_bleed)
        square = Image.new("RGBA", (1024, 1024))
        square.paste(render.NAVY_RGBA, (100, 100, 924, 924))
        with self.assertRaises(AssertionError):
            self.assert_rounded(square)

    @unittest.skipUnless(sys.platform == "darwin" and shutil.which("iconutil"), "needs macOS iconutil")
    def test_shipped_and_regenerated_icns_at_every_size(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp = Path(tmp)
            with Image.open(render.BRAND / "obserp-desktop-icon.png") as master:
                render.save_icns(tmp / "regenerated.icns", master)
                for name, icns in (
                    ("shipped", render.ROOT / "packaging/macos/icon.icns"),
                    ("regenerated", tmp / "regenerated.icns"),
                ):
                    iconset = tmp / f"{name}.iconset"
                    subprocess.run(["iconutil", "-c", "iconset", "-o", str(iconset), str(icns)], check=True)
                    self.assertEqual({p.name for p in iconset.iterdir()}, set(ICONSET_SIZES))
                    for filename, size in ICONSET_SIZES.items():
                        with self.subTest(asset=name, slot=filename), Image.open(iconset / filename) as frame:
                            self.assertEqual(frame.size, (size, size))
                            self.assert_rounded(frame)
                            expected = master.resize((size, size), Image.Resampling.LANCZOS)
                            self.assertEqual(frame.convert("RGBA").getchannel("A").tobytes(),
                                             expected.getchannel("A").tobytes())
            for filename in ICONSET_SIZES:
                with self.subTest(slot=filename), \
                        Image.open(tmp / "shipped.iconset" / filename) as shipped, \
                        Image.open(tmp / "regenerated.iconset" / filename) as regenerated:
                    self.assertEqual(shipped.convert("RGBA").tobytes(),
                                     regenerated.convert("RGBA").tobytes(),
                                     "the shipped eye and palette must match regeneration")


if __name__ == "__main__":
    unittest.main()
