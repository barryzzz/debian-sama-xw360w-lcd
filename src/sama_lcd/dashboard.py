"""Circular 480x480 dashboard combining the Omarchy logo with smooth rotating CPU/GPU/Temp telemetry."""

from dataclasses import dataclass
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw

from .metrics import SystemMetrics
from .render import load_font

SIZE = 480
CENTER = SIZE / 2.0
SLIDES = ("cpu", "gpu", "temp")

# Logo placement inside upper hemisphere of the 480x480 circular screen.
LOGO_MAX_WIDTH = 244
LOGO_MAX_HEIGHT = 220
LOGO_TOP = 36
LOGO_BOX = (132, 34, 348, 258)   # 216 x 224 partial-update box (~55 ms over USB)

# Telemetry panel partial-update box (no bottom pagination dots; balanced spacing).
PANEL_BOX = (84, 266, 396, 422)  # 312 x 156 partial-update box (~55 ms over USB)
DIVIDER_Y = 269
CONTENT_TOP_OFFSET = 10          # Relative to PANEL_BOX[1] (y = 276..422 slides during transition)
SLIDE_SHIFT_PX = 46

# Diagonal About-style sheen parameters over the repositioned logo.
SHEEN_SLANT = 0.7
SHEEN_HALF_WIDTH = 48.0
SHEEN_HIGHLIGHT = 175.0

# Refined static circular double-bezel (10px inset for off-axis bezel clearance).
BEZEL_OUTER_RADIUS = 226.5
BEZEL_OUTER_HALF = 2.6
BEZEL_INNER_RADIUS = 218.5
BEZEL_INNER_HALF = 0.75
CONTENT_CLIP_RADIUS = 212.0

# Palette (Tokyo Night / Omarchy).
COLOR_CPU = (0x9E, 0xCE, 0x6A)        # Omarchy green
COLOR_GPU = (0x7D, 0xCF, 0xFF)        # Sky cyan
COLOR_TEMP = (0xFF, 0x9E, 0x64)       # Warm peach/orange
COLOR_COOL = (0x7D, 0xCF, 0xFF)       # Cool cyan
COLOR_WARN = (0xE0, 0xAF, 0x68)       # Amber
COLOR_HOT = (0xF7, 0x76, 0x8E)        # Coral red
COLOR_TEXT = (0xF0, 0xF6, 0xFC)       # Crisp off-white
COLOR_MUTED = (0x8E, 0xA4, 0xBA)      # Label slate
COLOR_DIVIDER = (0x22, 0x34, 0x45)    # Subtle divider
COLOR_TRACK = (0x1B, 0x2A, 0x39)      # Progress bar track
COLOR_BADGE_BG = (0x16, 0x23, 0x30)   # Pill badge fill
COLOR_BEZEL_OUTER = (0x3D, 0x65, 0x4F)  # Harmonious soft Omarchy emerald bezel
COLOR_BEZEL_INNER = (0x1E, 0x31, 0x41)  # Delicate inner watch-dial hairline


def _blend_rgb(a: tuple[int, int, int], b: tuple[int, int, int], factor: float) -> tuple[int, int, int]:
    t = max(0.0, min(1.0, float(factor)))
    return (
        int(round(a[0] + (b[0] - a[0]) * t)),
        int(round(a[1] + (b[1] - a[1]) * t)),
        int(round(a[2] + (b[2] - a[2]) * t)),
    )


def _load_color(value: float | None, base_color: tuple[int, int, int],
                warn_at: float = 70.0, hot_at: float = 85.0) -> tuple[int, int, int]:
    if value is None:
        return base_color
    if value >= hot_at:
        return COLOR_HOT
    if value >= warn_at:
        return COLOR_WARN
    return base_color


def _temp_color(temp_c: float | None) -> tuple[int, int, int]:
    if temp_c is None:
        return COLOR_MUTED
    if temp_c >= 80.0:
        return COLOR_HOT
    if temp_c >= 65.0:
        return COLOR_WARN
    if temp_c >= 45.0:
        return COLOR_CPU
    return COLOR_COOL


def _temp_progress(temp_c: float | None) -> float:
    if temp_c is None:
        return 0.0
    return max(0.0, min(1.0, (temp_c - 20.0) / 75.0))


def _format_int(value: float | None) -> str:
    return "--" if value is None else f"{round(value):.0f}"


def _shift_horizontal(arr: np.ndarray, dx: int, fill: np.ndarray) -> np.ndarray:
    """Shift an (H, W, 3) array horizontally by dx pixels, filling exposed edges."""
    if dx == 0:
        return arr
    out = np.empty_like(arr)
    out[:] = fill
    width = arr.shape[1]
    if abs(dx) >= width:
        return out
    if dx > 0:
        out[:, dx:] = arr[:, :width - dx]
    else:
        out[:, :width + dx] = arr[:, -dx:]
    return out


@dataclass(frozen=True)
class PanelKey:
    """Comparable key for the telemetry panel so idle frames skip USB writes."""

    slide: str
    cpu_load_text: str
    gpu_load_text: str
    cpu_temp_text: str
    gpu_temp_text: str


@dataclass(frozen=True)
class RenderKey:
    """Comparable key representing everything visually distinct in a full frame."""

    slide: str
    cpu_load_text: str
    gpu_load_text: str
    cpu_temp_text: str
    gpu_temp_text: str
    sheen_step: int | None


class LogoDashboard:
    """Precomputed 480x480 circular dashboard with fast partial updates for smooth transitions."""

    def __init__(self, logo_path: Path):
        self.logo_path = Path(logo_path)
        self.bg_rgb, self._base, self._mask, self._sheen_pos, self._sheen_start, self._sheen_end = (
            self._prepare_logo(self.logo_path)
        )
        self._bg_f = np.asarray(self.bg_rgb, dtype=np.float32)
        self._base_with_bezel = self._render_static_bezel(self._base)

        # Slice precomputed arrays for fast partial-region rendering (~1-3 ms/frame).
        lx0, ly0, lx1, ly1 = LOGO_BOX
        self._logo_base = self._base_with_bezel[ly0:ly1, lx0:lx1]
        self._logo_mask = self._mask[ly0:ly1, lx0:lx1]
        self._logo_sheen_pos = self._sheen_pos[ly0:ly1, lx0:lx1]

        px0, py0, px1, py1 = PANEL_BOX
        self._panel_base = self._base_with_bezel[py0:py1, px0:px1]
        self._panel_clip_alpha = self._prepare_panel_clip_mask()

    @staticmethod
    def _prepare_logo(path: Path):
        with Image.open(path) as source:
            rgb = source.convert("RGB")
        arr = np.asarray(rgb, dtype=np.int16)
        bg = arr[0, 0]
        bg_rgb = (int(bg[0]), int(bg[1]), int(bg[2]))
        fg_mask = np.abs(arr - bg).max(axis=2) > 24
        ys, xs = np.where(fg_mask)

        if xs.size:
            crop_box = (int(xs.min()), int(ys.min()), int(xs.max()) + 1, int(ys.max()) + 1)
            cropped = rgb.crop(crop_box)
        else:
            cropped = rgb

        scale = min(LOGO_MAX_WIDTH / max(1, cropped.width), LOGO_MAX_HEIGHT / max(1, cropped.height))
        new_size = (max(1, round(cropped.width * scale)), max(1, round(cropped.height * scale)))
        resized = cropped.resize(new_size, Image.Resampling.LANCZOS)

        canvas = Image.new("RGB", (SIZE, SIZE), bg_rgb)
        paste_x = (SIZE - new_size[0]) // 2
        paste_y = LOGO_TOP + (LOGO_MAX_HEIGHT - new_size[1]) // 2
        canvas.paste(resized, (paste_x, paste_y))

        base = np.asarray(canvas, dtype=np.float32)
        bg_f = np.asarray(bg_rgb, dtype=np.float32)
        diff = np.abs(base - bg_f).max(axis=2)
        peak = float(diff.max()) if diff.size else 0.0
        scale_norm = max(80.0, peak * 0.75)
        mask = np.where(diff > 18.0, np.clip((diff - 18.0) / scale_norm, 0.0, 1.0), 0.0).astype(np.float32)

        yy, xx = np.mgrid[0:SIZE, 0:SIZE].astype(np.float32)
        sheen_pos = xx + yy * SHEEN_SLANT
        covered = sheen_pos[mask > 0.1]
        start = float(covered.min()) - SHEEN_HALF_WIDTH if covered.size else -SHEEN_HALF_WIDTH
        end = float(covered.max()) + SHEEN_HALF_WIDTH if covered.size else SIZE * (1.0 + SHEEN_SLANT) + SHEEN_HALF_WIDTH
        return bg_rgb, base, mask, sheen_pos, start, end

    def _render_static_bezel(self, base: np.ndarray) -> np.ndarray:
        yy, xx = np.mgrid[0:SIZE, 0:SIZE].astype(np.float32)
        radius = np.hypot(xx - (CENTER - 0.5), yy - (CENTER - 0.5))

        out = base.copy()

        # Subtle inner dial hairline.
        inner_dist = np.abs(radius - BEZEL_INNER_RADIUS)
        inner_alpha = np.clip(BEZEL_INNER_HALF + 0.65 - inner_dist, 0.0, 1.0)[..., None]
        inner_rgb = np.asarray(COLOR_BEZEL_INNER, dtype=np.float32)
        out = out * (1.0 - inner_alpha) + inner_rgb * inner_alpha

        # Outer refined circular bezel with gentle ambient glow.
        outer_dist = np.abs(radius - BEZEL_OUTER_RADIUS)
        outer_core = np.clip(BEZEL_OUTER_HALF + 0.65 - outer_dist, 0.0, 1.0)
        outer_glow = np.clip(1.0 - np.maximum(0.0, outer_dist - BEZEL_OUTER_HALF) / 5.0, 0.0, 1.0) ** 2 * 0.28
        outer_alpha = np.maximum(outer_core, outer_glow)[..., None]
        outer_rgb = np.asarray(COLOR_BEZEL_OUTER, dtype=np.float32)
        out = out * (1.0 - outer_alpha) + outer_rgb * outer_alpha
        return np.clip(out, 0.0, 255.0)

    @staticmethod
    def _prepare_panel_clip_mask() -> np.ndarray:
        """Smooth circular mask inside PANEL_BOX so sliding telemetry never clips the bezel."""
        px0, py0, px1, py1 = PANEL_BOX
        yy, xx = np.mgrid[py0:py1, px0:px1].astype(np.float32)
        radius = np.hypot(xx - (CENTER - 0.5), yy - (CENTER - 0.5))
        return np.clip((CONTENT_CLIP_RADIUS - radius) / 3.0, 0.0, 1.0)[..., None]

    def panel_key(self, metrics: SystemMetrics, slide: str) -> PanelKey:
        return PanelKey(
            slide=slide,
            cpu_load_text=_format_int(metrics.cpu_load),
            gpu_load_text=_format_int(metrics.gpu_load),
            cpu_temp_text=_format_int(metrics.cpu_temp),
            gpu_temp_text=_format_int(metrics.gpu_temp),
        )

    def render_key(self, metrics: SystemMetrics, slide: str,
                   sheen_progress: float | None = None) -> RenderKey:
        sheen_step = None if sheen_progress is None else round(max(0.0, min(1.0, sheen_progress)) * 100)
        return RenderKey(
            slide=slide,
            cpu_load_text=_format_int(metrics.cpu_load),
            gpu_load_text=_format_int(metrics.gpu_load),
            cpu_temp_text=_format_int(metrics.cpu_temp),
            gpu_temp_text=_format_int(metrics.gpu_temp),
            sheen_step=sheen_step,
        )

    def _slide_accent(self, metrics: SystemMetrics, slide: str) -> tuple[int, int, int]:
        if slide == "cpu":
            return _load_color(metrics.cpu_load, COLOR_CPU, warn_at=70.0, hot_at=85.0)
        if slide == "gpu":
            return _load_color(metrics.gpu_load, COLOR_GPU, warn_at=75.0, hot_at=90.0)
        temps = [t for t in (metrics.cpu_temp, metrics.gpu_temp) if t is not None]
        peak = max(temps) if temps else None
        return COLOR_HOT if (peak is not None and peak >= 80.0) else COLOR_TEMP

    def render_logo_region(self, sheen_progress: float | None = None) -> tuple[Image.Image, int, int]:
        """Render only the logo bounding box for fast ~18 FPS sheen updates."""
        if sheen_progress is None:
            pixels = self._logo_base
        else:
            t = max(0.0, min(1.0, float(sheen_progress)))
            center = self._sheen_start + (self._sheen_end - self._sheen_start) * t
            intensity = np.clip(1.0 - np.abs(self._logo_sheen_pos - center) / SHEEN_HALF_WIDTH, 0.0, 1.0)
            intensity = intensity * intensity * (3.0 - 2.0 * intensity)
            pixels = np.clip(
                self._logo_base + (intensity * SHEEN_HIGHLIGHT)[..., None] * self._logo_mask[..., None],
                0.0,
                255.0,
            )
        return Image.fromarray(pixels.astype(np.uint8), "RGB"), LOGO_BOX[0], LOGO_BOX[1]

    def _render_panel_content_array(self, metrics: SystemMetrics, slide: str) -> np.ndarray:
        """Render a single slide's telemetry content (without bezel) inside PANEL_BOX coordinates."""
        if slide not in SLIDES:
            raise ValueError(f"未知轮播页面：{slide}")
        px0, py0, px1, py1 = PANEL_BOX
        w, h = px1 - px0, py1 - py0
        panel = Image.new("RGB", (w, h), self.bg_rgb)
        draw = ImageDraw.Draw(panel)
        accent = self._slide_accent(metrics, slide)
        cx = CENTER - px0

        if slide == "cpu":
            self._draw_load_content(draw, cx, py0, "CPU LOAD", metrics.cpu_load, accent)
        elif slide == "gpu":
            self._draw_load_content(draw, cx, py0, "GPU LOAD", metrics.gpu_load, accent)
        else:
            self._draw_temp_content(draw, cx, py0, metrics.cpu_temp, metrics.gpu_temp, accent)
        return np.asarray(panel, dtype=np.float32)

    def _composite_panel(self, content_arr: np.ndarray, accent: tuple[int, int, int]) -> Image.Image:
        """Blend masked telemetry content with the static bezel base and draw the anchor divider."""
        blended = self._panel_base * (1.0 - self._panel_clip_alpha) + content_arr * self._panel_clip_alpha
        image = Image.fromarray(np.clip(blended, 0.0, 255.0).astype(np.uint8), "RGB")
        draw = ImageDraw.Draw(image)
        self._draw_divider(draw, PANEL_BOX[0], PANEL_BOX[1], accent)
        return image

    def render_panel_region(self, metrics: SystemMetrics, slide: str) -> tuple[Image.Image, int, int]:
        """Render only the telemetry panel box for fast ~18 FPS live metric updates."""
        content = self._render_panel_content_array(metrics, slide)
        accent = self._slide_accent(metrics, slide)
        return self._composite_panel(content, accent), PANEL_BOX[0], PANEL_BOX[1]

    def render_transition_region(
        self,
        metrics: SystemMetrics,
        from_slide: str,
        to_slide: str,
        progress: float,
    ) -> tuple[Image.Image, int, int]:
        """Render an eased slide + crossfade frame between two telemetry slides."""
        t = max(0.0, min(1.0, float(progress)))
        if t <= 0.0:
            return self.render_panel_region(metrics, from_slide)
        if t >= 1.0:
            return self.render_panel_region(metrics, to_slide)

        # Shared-axis glide: quick clean fade-out to the left, then silky ease-out glide-in from the right.
        out_t = min(1.0, t / 0.42)
        out_ease = out_t * out_t
        in_t = max(0.0, (t - 0.30) / 0.70)
        in_ease = 1.0 - (1.0 - in_t) ** 3

        shift_out = -round(SLIDE_SHIFT_PX * out_ease)
        shift_in = round(SLIDE_SHIFT_PX * (1.0 - in_ease))
        alpha_out = 1.0 - out_ease
        alpha_in = in_ease

        combined = self._bg_f.copy()
        if alpha_out > 0.01:
            from_arr = self._render_panel_content_array(metrics, from_slide)
            from_shifted = _shift_horizontal(from_arr, shift_out, self._bg_f)
            combined = combined + (from_shifted - self._bg_f) * alpha_out
        if alpha_in > 0.01:
            to_arr = self._render_panel_content_array(metrics, to_slide)
            to_shifted = _shift_horizontal(to_arr, shift_in, self._bg_f)
            combined = combined + (to_shifted - self._bg_f) * alpha_in

        accent_ease = 1.0 - (1.0 - t) ** 3
        accent = _blend_rgb(self._slide_accent(metrics, from_slide), self._slide_accent(metrics, to_slide), accent_ease)
        return self._composite_panel(combined, accent), PANEL_BOX[0], PANEL_BOX[1]

    def render(self, metrics: SystemMetrics, slide: str = "cpu",
               sheen_progress: float | None = None) -> Image.Image:
        """Render a full 480x480 frame (initial screen sync & offline preview)."""
        canvas = Image.fromarray(self._base_with_bezel.astype(np.uint8), "RGB")
        if sheen_progress is not None:
            logo_img, lx, ly = self.render_logo_region(sheen_progress)
            canvas.paste(logo_img, (lx, ly))
        panel_img, px, py = self.render_panel_region(metrics, slide)
        canvas.paste(panel_img, (px, py))
        return canvas

    def _draw_divider(self, draw: ImageDraw.ImageDraw, ox: int, oy: int, accent: tuple[int, int, int]) -> None:
        y = DIVIDER_Y - oy
        draw.rounded_rectangle((92 - ox, y, 388 - ox, y + 2), radius=1, fill=COLOR_DIVIDER)
        draw.rounded_rectangle((194 - ox, y, 286 - ox, y + 2), radius=1, fill=accent)

    def _draw_badge(self, draw: ImageDraw.ImageDraw, text: str, accent: tuple[int, int, int],
                    cx: float, cy: int) -> None:
        font = load_font(17, "mono_bold")
        bbox = draw.textbbox((0, 0), text, font=font)
        text_w = bbox[2] - bbox[0]
        pad_x = 16
        half_w = (text_w // 2) + pad_x
        half_h = 14
        border = _blend_rgb(self.bg_rgb, accent, 0.55)
        draw.rounded_rectangle(
            (round(cx) - half_w, cy - half_h, round(cx) + half_w, cy + half_h),
            radius=half_h,
            fill=_blend_rgb(self.bg_rgb, COLOR_BADGE_BG, 0.9),
            outline=border,
            width=1,
        )
        draw.text((cx, cy), text, font=font, fill=accent, anchor="mm")

    @staticmethod
    def _draw_value_with_unit(draw: ImageDraw.ImageDraw, cx: float, baseline_y: float,
                              value_text: str, unit_text: str,
                              value_size: int, unit_size: int,
                              unit_color: tuple[int, int, int], gap: int = 3) -> None:
        value_font = load_font(value_size, "mono_bold")
        unit_font = load_font(unit_size, "mono_bold")
        vb = draw.textbbox((0, 0), value_text, font=value_font, anchor="ls")
        ub = draw.textbbox((0, 0), unit_text, font=unit_font, anchor="ls")
        vw = vb[2] - vb[0]
        uw = ub[2] - ub[0]
        total_w = vw + gap + uw
        start_x = cx - total_w / 2.0
        draw.text((start_x - vb[0], baseline_y), value_text, font=value_font, fill=COLOR_TEXT, anchor="ls")
        draw.text((start_x + vw + gap - ub[0], baseline_y), unit_text, font=unit_font, fill=unit_color, anchor="ls")

    def _draw_progress_bar(self, draw: ImageDraw.ImageDraw, x0: int, y0: int, width: int, height: int,
                           fraction: float | None, color: tuple[int, int, int]) -> None:
        radius = height // 2
        draw.rounded_rectangle((x0, y0, x0 + width, y0 + height), radius=radius, fill=COLOR_TRACK)
        if fraction is None:
            return
        clamped = max(0.0, min(1.0, fraction))
        if clamped <= 0.0:
            return
        fill_w = max(height, round(width * clamped))
        draw.rounded_rectangle((x0, y0, x0 + fill_w, y0 + height), radius=radius, fill=color)

    def _draw_load_content(self, draw: ImageDraw.ImageDraw, cx: float, oy: int,
                           label: str, load: float | None, accent: tuple[int, int, int]) -> None:
        self._draw_badge(draw, label, accent, cx=cx, cy=302 - oy)
        self._draw_value_with_unit(
            draw,
            cx=cx,
            baseline_y=383 - oy,
            value_text=_format_int(load),
            unit_text="%",
            value_size=66,
            unit_size=34,
            unit_color=accent,
            gap=4,
        )
        fraction = None if load is None else load / 100.0
        bar_w = 236
        self._draw_progress_bar(
            draw,
            x0=round(cx - bar_w / 2),
            y0=403 - oy,
            width=bar_w,
            height=10,
            fraction=fraction,
            color=accent,
        )

    def _draw_temp_content(self, draw: ImageDraw.ImageDraw, cx: float, oy: int,
                           cpu_temp: float | None, gpu_temp: float | None,
                           accent: tuple[int, int, int]) -> None:
        self._draw_badge(draw, "TEMPERATURE", accent, cx=cx, cy=302 - oy)
        label_font = load_font(17, "mono_bold")

        # Vertical divider between CPU and GPU columns.
        mid_x = round(cx)
        draw.rounded_rectangle((mid_x - 1, 332 - oy, mid_x + 1, 412 - oy), radius=1, fill=COLOR_DIVIDER)

        columns = (
            (cx - 82, "CPU", cpu_temp),
            (cx + 82, "GPU", gpu_temp),
        )
        for col_x, title, temp in columns:
            t_color = _temp_color(temp)
            draw.text((col_x, 339 - oy), title, font=label_font, fill=COLOR_MUTED, anchor="mm")
            self._draw_value_with_unit(
                draw,
                cx=col_x,
                baseline_y=390 - oy,
                value_text=_format_int(temp),
                unit_text="°C",
                value_size=44,
                unit_size=21,
                unit_color=t_color,
                gap=2,
            )
            self._draw_progress_bar(
                draw,
                x0=round(col_x - 48),
                y0=404 - oy,
                width=96,
                height=8,
                fraction=None if temp is None else _temp_progress(temp),
                color=t_color,
            )
