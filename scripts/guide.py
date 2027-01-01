#!/usr/bin/env python3
"""Put the numbers on the guide's pictures. Needs Pillow.

  scripts/shots.py SHOTS && scripts/guide.py SHOTS     (writes docs/guide/)
"""
import sys
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont

# picture -> bottom edge, and where each number goes
MARKS = {
    "panel-network": (1380, [(44, 94), (922, 104), (44, 182), (44, 304), (44, 516), (44, 1252), (680, 512), (680, 762), (680, 967)]),
    "panel-country": (1440, [(514, 96), (44, 158), (44, 451), (44, 794), (44, 1137), (680, 451), (680, 845)]),
    "panel-sites": (560, [(44, 96), (428, 121), (593, 121), (672, 121), (806, 121), (1030, 121)]),
    "panel-server": (690, [(44, 94), (44, 165), (44, 230), (680, 230), (44, 442), (680, 442)]),
    "panel-events": (580, [(44, 96), (648, 66), (1086, 66), (44, 148), (44, 194)]),
}


def number(d, x, y, n, font, r=13):
    d.ellipse((x - r - 2, y - r - 2, x + r + 2, y + r + 2), fill="#11131a")
    d.ellipse((x - r, y - r, x + r, y + r), fill="#f5bde6")
    d.text((x, y), str(n), font=font, fill="#11131a", anchor="mm")


def mark(source, target, bottom, points):
    im = Image.open(source).convert("RGB")
    im = im.crop((0, 0, im.width, bottom))
    d = ImageDraw.Draw(im)
    font = ImageFont.load_default(17)
    for n, (x, y) in enumerate(points, 1):
        number(d, x, y, n, font)
    im.save(target, optimize=True)


if __name__ == "__main__":
    out = Path(__file__).resolve().parent.parent / "docs/guide"
    for name, (bottom, points) in MARKS.items():
        mark(Path(sys.argv[1]) / f"{name}.png", out / f"{name.removeprefix('panel-')}.png", bottom, points)
