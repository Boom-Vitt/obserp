# Launch screen assets

The launch screen and native splash display the transparent 256-pixel
`ui/public/brandmark.png` at 80 points. The `StageBackground` color is
`#F6F6F7` in light mode and `#000000` in dark mode. After running
`packaging/brand/render.py`, copy the transparent brandmark back to
`LaunchImage.png` because the generator writes an opaque icon here.

The adjacent AppIcon catalog uses `app/icon.png`, flattened onto `#0b1222` in an
RGB context without an alpha channel, then resized with `sips` to every size in
its `Contents.json`. The source artwork's opaque white background is preserved.
