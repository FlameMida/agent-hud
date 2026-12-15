"""Shared vector artwork. All SVG text is outlined for standalone Markdown previews."""

import base64
import unicodedata
from dataclasses import dataclass
from functools import lru_cache
from io import BytesIO
from pathlib import Path
from xml.sax.saxutils import escape, quoteattr

import numpy as np
import resvg_py
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.ttLib import TTFont
from PIL import Image, ImageEnhance

SOURCE = Path(__file__).resolve().parent
FONTS = {
    "word": ("Supplemental/Arial Rounded Bold.ttf", 0),
    "bold": ("Avenir Next.ttc", 0),
    "heavy": ("Avenir Next.ttc", 8),
    "medium": ("Avenir Next.ttc", 5),
    "code": ("~/Library/Fonts/SourceCodePro-Semibold.ttf", 0),
    "mono": ("~/Library/Fonts/SourceCodePro-Medium.ttf", 0),
    "zh-CN": ("Hiragino Sans GB.ttc", 2),
    "zh-TW": ("STHeiti Medium.ttc", 0),
    "ja": ("ヒラギノ角ゴシック W6.ttc", 0),
    "ko": ("AppleSDGothicNeo.ttc", 6),
}


@dataclass(frozen=True)
class Theme:
    name: str
    ink: str
    muted: str
    purple: str
    orange: str
    paper: str
    panel: str
    tile: str
    line: str
    accent: str
    inverse: str


LIGHT = Theme(
    "light",
    "#251C4A",
    "#51436F",
    "#6942D5",
    "#FC7839",
    "#F5F2FF",
    "#FFFFFF",
    "#ECE6FE",
    "#D8CEF5",
    "#A48BE6",
    "#F9F7FF",
)
DARK = Theme(
    "dark",
    "#F7F3FF",
    "#CCC1EA",
    "#B49AFF",
    "#FFA25F",
    "#19162C",
    "#292440",
    "#3A315C",
    "#4D416D",
    "#8871D4",
    "#271D48",
)
THEMES = (LIGHT, DARK)


@lru_cache(None)
def font(face):
    name, index = FONTS[face]
    path = (
        Path("/System/Library/Fonts")
        / Path(unicodedata.normalize("NFD", name)).expanduser()
    )
    f = TTFont(path, fontNumber=index, lazy=True)
    return f.getGlyphSet(), f.getBestCmap(), f["head"].unitsPerEm


@lru_cache(None)
def glyph(face, c):
    glyphs, cmap, units = font(face)
    if ord(c) not in cmap:
        raise ValueError(f"{face} cannot draw {c!r}")
    g = glyphs[cmap[ord(c)]]
    pen = SVGPathPen(glyphs)
    g.draw(pen)
    return pen.getCommands(), g.width / units


def measure(s, sz, face="bold", track=0):
    return sum(glyph(face, c)[1] * sz for c in s) + track * max(0, len(s) - 1)


class Sheet:
    def __init__(self, w, h, title, desc, locale="en"):
        self.w, self.h, self.title, self.desc, self.locale = w, h, title, desc, locale
        self.defs = {}

    def text(
        self,
        x,
        y,
        s,
        sz,
        color,
        face="bold",
        track=0,
        anchor="start",
        width=None,
        stroke=0,
        limit=None,
    ):
        face = "bold" if face == "en" else face
        natural = measure(s, sz, face, track)
        if limit and natural > limit:
            sz *= limit / natural
            track *= limit / natural
            natural = measure(s, sz, face, track)
        scale = sz / font(face)[2]
        stretch = width / natural if width else 1
        x -= natural * stretch * {"start": 0, "center": 0.5, "end": 1}[anchor]
        parts = []
        cursor = 0
        for c in s:
            d, advance = glyph(face, c)
            if d:
                key = f"g-{face}-{ord(c):x}"
                if key not in self.defs:
                    self.defs[key] = f'<path id="{key}" d="{d}"/>'
                parts.append(f'<use xlink:href="#{key}" x="{cursor / scale:.3f}"/>')
            cursor += advance * sz + track
        edge = (
            f' stroke="{color}" stroke-width="{stroke / scale:.3f}" stroke-linejoin="round"'
            if stroke
            else ""
        )
        return (
            f'<g aria-label={quoteattr(s)} transform="translate({x:.3f} {y}) scale({scale * stretch:.8f} {-scale:.8f})" fill="{color}"{edge}>'
            + "".join(parts)
            + "</g>\n"
        )

    def svg(self, content):
        defs = "\n".join(self.defs.values())
        return (
            f'<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="{self.w}" height="{self.h}" viewBox="0 0 {self.w} {self.h}" xml:lang="{self.locale}" role="img" aria-labelledby="title desc">\n'
            f'<title id="title">{escape(self.title)}</title>\n<desc id="desc">{escape(self.desc)}</desc>\n'
            f"<defs>\n{defs}\n</defs>\n{content}\n</svg>\n"
        )

    def adaptive(self, draw):
        body = "<style>@media (prefers-color-scheme: dark){.hud-light{display:none}.hud-dark{display:inline}}</style>\n"
        body += '<g class="hud-light">\n' + draw(LIGHT) + "</g>\n"
        body += '<g class="hud-dark" display="none">\n' + draw(DARK) + "</g>"
        return self.svg(body)


def render(svg, zoom=1):
    return resvg_py.svg_to_bytes(svg_string=svg, skip_system_fonts=True, zoom=zoom)


def group(body, label):
    return f"<g aria-label={quoteattr(label)}>\n{body}</g>\n"


def rect(x, y, w, h, fill, r=0):
    return f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="{r}" fill="{fill}"/>'


def disk(x, y, r, fill):
    return f'<circle cx="{x}" cy="{y}" r="{r}" fill="{fill}"/>'


def line(d, color, sw=2):
    return f'<path d="{d}" fill="none" stroke="{color}" stroke-width="{sw}" stroke-linecap="round" stroke-linejoin="round"/>'


def shape(d, color):
    return f'<path d="{d}" fill="{color}" fill-rule="evenodd"/>'


def at(x, y, scale, body):
    return f'<g transform="translate({x:.3f} {y:.3f}) scale({scale:.6f})">{body}</g>\n'


def mark(x, y, size, t, mono=None, small=False):
    # The >_ prompt is cut through the upper left key so the one-colour mark
    # works on any surface, including a transparent background.
    main = mono or t.purple
    orange = mono or t.orange
    key = "M6 0H14Q20 0 20 6V14Q20 20 14 20H6Q0 20 0 14V6Q0 0 6 0Z"
    cut = (
        "M4 6L6 4L12 10L6 16L4 14L8 10ZM11 13H17V16H11Z"
        if small
        else "M4 6L5.8 4.2L11.6 10L5.8 15.8L4 14L8 10ZM11 13H16.6V15.5H11Z"
    )
    body = shape(key + cut, main) + disk(33, 10, 10, orange)
    body += rect(0, 23, 20, 20, main, 6) + rect(23, 23, 20, 20, main, 6)
    return at(x, y, size / 43, body)


def keycap(x, y, w, h, top, base, r=12):
    return rect(x, y + 4, w, h - 4, base, r) + rect(x, y, w, h - 4, top, r)


def photo(im, w, h):
    buf = BytesIO()
    im.save(buf, "JPEG", quality=92, subsampling=0, optimize=True)
    data = base64.b64encode(buf.getvalue()).decode("ascii")
    return f'<image width="{w}" height="{h}" preserveAspectRatio="none" xlink:href="data:image/jpeg;base64,{data}"/>\n'


@lru_cache(None)
def backdrop(subject, mode, w, h):
    """Extend the blank edge of the Blender set to leave room for typography."""
    path = SOURCE / "renders" / f"{subject}-{mode}"
    frame = path.with_suffix(".png")
    im = Image.open(frame if frame.exists() else path.with_suffix(".jpg")).convert(
        "RGB"
    )
    dark = mode == "dark"
    stack = subject == "stack"
    im = ImageEnhance.Color(im).enhance(1.07 if dark else 1.14)
    im = ImageEnhance.Contrast(im).enhance(1.035)
    W, H = w * 2, h * 2
    bw = 1696 if stack else (1328 if w == 1200 else 1456)
    im = im.resize((bw, round(im.height * bw / im.width)), Image.Resampling.LANCZOS)
    top = (im.height - H) // 2 + (15 if h == 480 else 0)
    if top < 0:
        top = 28
        edge = np.array(im)[-12:].mean(axis=0, keepdims=True)
        strip = np.repeat(edge, H - im.height + top, axis=0).astype("uint8")
        im = Image.fromarray(np.concatenate([np.asarray(im), strip], axis=0))
    pixels = np.asarray(im.crop((0, top, bw, top + H)), dtype=np.float32)
    if stack:
        pixels = pixels[:, ::-1]
    result = np.empty((H, W, 3), dtype=np.float32)
    left = W - bw
    result[:, left:] = pixels
    x = np.linspace(0, 1, left, dtype=np.float32)[None, :, None]
    y = np.linspace(0, 1, H, dtype=np.float32)[:, None, None]
    target = (
        np.array([29, 23, 53] if dark else [239, 232, 255]) - np.array([6, 9, 5]) * y
    )
    edge = pixels[:, :12].mean(axis=1)[:, None, :]
    result[:, :left] = edge * x**2 + target * (1 - x**2)
    lift = 0.42 if dark else 0.34
    mask = lift * (1 - np.clip((np.arange(W) - left + 330) / 530, 0, 1))[None, :, None]
    result = result * (1 - mask) + mask * np.array(
        [24, 19, 43] if dark else [255, 251, 255]
    )
    if stack:
        result = result[:, ::-1]
    return photo(Image.fromarray(result.clip(0, 255).astype("uint8")), w, h)
