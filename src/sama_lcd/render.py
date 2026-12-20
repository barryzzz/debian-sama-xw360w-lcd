"""Font loading and fallback square/circle layout renderer."""

from functools import lru_cache
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont

SIZE = (480, 480)  # Verified Turing rev C 2.1-inch circular display resolution.

_FONT_CANDIDATES = {
    "mono_bold": (
        Path("/usr/share/fonts/TTF/JetBrainsMonoNerdFont-Bold.ttf"),
        Path("/usr/share/fonts/Adwaita/AdwaitaMono-Bold.ttf"),
        Path("/usr/share/fonts/liberation/LiberationMono-Bold.ttf"),
        Path("/usr/share/fonts/truetype/dejavu/DejaVuSansMono-Bold.ttf"),
        Path("/usr/share/fonts/TTF/DejaVuSansMono-Bold.ttf"),
        Path("/usr/share/fonts/noto/NotoSans-Bold.ttf"),
        Path("/usr/share/fonts/liberation/LiberationSans-Bold.ttf"),
        Path("/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf"),
        Path("/usr/share/fonts/TTF/DejaVuSans-Bold.ttf"),
    ),
    "mono": (
        Path("/usr/share/fonts/TTF/JetBrainsMonoNerdFont-Regular.ttf"),
        Path("/usr/share/fonts/Adwaita/AdwaitaMono-Regular.ttf"),
        Path("/usr/share/fonts/liberation/LiberationMono-Regular.ttf"),
        Path("/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf"),
        Path("/usr/share/fonts/TTF/DejaVuSansMono.ttf"),
        Path("/usr/share/fonts/noto/NotoSans-Regular.ttf"),
        Path("/usr/share/fonts/liberation/LiberationSans-Regular.ttf"),
        Path("/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"),
        Path("/usr/share/fonts/TTF/DejaVuSans.ttf"),
    ),
    "sans_bold": (
        Path("/usr/share/fonts/noto/NotoSans-Bold.ttf"),
        Path("/usr/share/fonts/liberation/LiberationSans-Bold.ttf"),
        Path("/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf"),
        Path("/usr/share/fonts/TTF/DejaVuSans-Bold.ttf"),
        Path("/usr/share/fonts/TTF/JetBrainsMonoNerdFont-Bold.ttf"),
    ),
    "sans": (
        Path("/usr/share/fonts/noto/NotoSans-Medium.ttf"),
        Path("/usr/share/fonts/noto/NotoSans-Regular.ttf"),
        Path("/usr/share/fonts/liberation/LiberationSans-Regular.ttf"),
        Path("/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"),
        Path("/usr/share/fonts/TTF/DejaVuSans.ttf"),
        Path("/usr/share/fonts/TTF/JetBrainsMonoNerdFont-Regular.ttf"),
    ),
}


@lru_cache(maxsize=64)
def load_font(size: int, style: str = "sans_bold"):
    for path in _FONT_CANDIDATES.get(style, _FONT_CANDIDATES["sans_bold"]):
        if path.exists():
            return ImageFont.truetype(str(path), size)
    return ImageFont.load_default(size=size)


def _font(size: int):
    return load_font(size, "sans_bold")


def frame(temp: float | None, usage: float | None, background: Path | None = None,
          trial: bool = False) -> Image.Image:
    if background:
        with Image.open(background) as source:
            image = source.convert("RGB").resize(SIZE, Image.Resampling.LANCZOS)
    else:
        image = Image.new("RGB", SIZE, "#101922")
    draw = ImageDraw.Draw(image)
    draw.ellipse((8, 8, 472, 472), outline="#3f7894", width=5)
    draw.text((93, 66), "CPU", font=_font(44), fill="#75d6e6")
    if trial:
        draw.text((88, 190), "TEST", font=_font(68), fill="white")
        draw.text((184, 390), "UP", font=_font(22), fill="#75d6e6")
    else:
        t = "--" if temp is None else f"{temp:.1f}"
        u = "--" if usage is None else f"{usage:.0f}"
        draw.text((90, 147), f"{t}°C", font=_font(59), fill="white")
        draw.text((89, 285), "LOAD", font=_font(32), fill="#75d6e6")
        draw.text((215, 280), f"{u}%", font=_font(55), fill="white")
    return image

