#!/usr/bin/env python3
"""Render an Omarchy About braille-art logo to a 480x480 LCD image."""

import argparse
from pathlib import Path

from PIL import Image

# Braille dot positions in a 2x4 cell and their bit numbers.
DOTS = {
    (0, 0): 0, (0, 1): 1, (0, 2): 2, (1, 0): 3,
    (1, 1): 4, (1, 2): 5, (0, 3): 6, (1, 3): 7,
}


def decode(lines: list[str]) -> Image.Image:
    width = max((len(line) for line in lines), default=0)
    mask = Image.new("L", (width * 2, len(lines) * 4), 0)
    pixels = mask.load()
    for row, line in enumerate(lines):
        for column, character in enumerate(line):
            value = ord(character) - 0x2800
            if not 0 <= value <= 0xFF:
                continue
            for (dx, dy), bit in DOTS.items():
                if value & (1 << bit):
                    pixels[column * 2 + dx, row * 4 + dy] = 255
    return mask


def render(source: Path, output: Path, color: str, background: str, margin: int) -> None:
    mask = decode(source.read_text(encoding="utf-8").splitlines())
    box = mask.getbbox()
    if box is None:
        raise SystemExit("输入中没有可渲染的盲文字符")
    mask = mask.crop(box)
    limit = 480 - 2 * margin
    scale = min(limit / mask.width, limit / mask.height)
    size = (max(1, round(mask.width * scale)), max(1, round(mask.height * scale)))
    mask = mask.resize(size, Image.Resampling.LANCZOS)
    image = Image.new("RGB", (480, 480), background)
    image.paste(Image.new("RGB", size, color), ((480 - size[0]) // 2, (480 - size[1]) // 2), mask)
    image.save(output)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path, help="Omarchy About 点阵文本，如 ~/.config/omarchy/branding/about.txt")
    parser.add_argument("output", type=Path, help="输出的 480x480 PNG")
    parser.add_argument("--color", default="#9ece6a", help="logo 颜色，默认 Omarchy 绿")
    parser.add_argument("--background", default="#101922", help="背景颜色")
    parser.add_argument("--margin", type=int, default=28, help="四周留白像素")
    args = parser.parse_args()
    render(args.source, args.output, args.color, args.background, args.margin)


if __name__ == "__main__":
    main()
