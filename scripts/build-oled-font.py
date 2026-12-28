#!/usr/bin/env python3
"""Renders DejaVu Sans Mono into the bitmap fonts of internal/oled.

Needs Pillow and fonts-dejavu-core on the build machine, not on the box.
File: width, height, then per glyph the code point (3 bytes, big endian) and
the rows, each padded to whole bytes, first pixel in the highest bit.
"""
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

OUT = Path(__file__).resolve().parent.parent / "internal" / "oled"
DEJAVU = "/usr/share/fonts/truetype/dejavu/DejaVuSansMono%s.ttf"
TEXT = [(0x20, 0x7E), (0xA0, 0x17F), (0x218, 0x21B), (0x370, 0x3FF), (0x400, 0x45F), (0x490, 0x491),
        (0x2010, 0x2027), (0x20AC, 0x20AC), (0x2190, 0x2193), (0x25A0, 0x25B6), (0x266A, 0x266B)]
BIG = [(0x20, 0x20), (0x2D, 0x3A), (0x3E, 0x3E)]


def build(name, style, size, ranges):
    font = ImageFont.truetype(DEJAVU % style, size)
    width = round(font.getlength("0"))
    boxes = [font.getbbox(c) for c in "0ÉgjÅ"]
    top, bottom = min(b[1] for b in boxes), max(b[3] for b in boxes)
    if ranges is BIG:
        top, bottom = font.getbbox("0")[1], font.getbbox("0")[3]
    height = bottom - top
    data = bytearray([width, height])
    for first, last in ranges:
        for code in range(first, last + 1):
            char = chr(code)
            if not char.isprintable() and code != 0xA0:
                continue
            image = Image.new("1", (width, height), 0)
            draw = ImageDraw.Draw(image)
            draw.fontmode = "1"
            draw.text((0, -top), char, font=font, fill=1)
            data += code.to_bytes(3, "big")
            data += image.tobytes()
    (OUT / name).write_bytes(data)
    print(name, width, height, len(data))


build("font-text.bin", "", 10, TEXT)
build("font-big.bin", "-Bold", 26, BIG)
