"""Three distinct built-in 480x480 circular LCD preset styles and factory helper."""

from __future__ import annotations

from datetime import datetime
import math
from pathlib import Path
from typing import Any

import numpy as np
from PIL import Image, ImageDraw

from .config import LAYOUTS_DIR, PROJECT_ROOT, resolve_project_path
from .dashboard import (
    COLOR_BADGE_BG,
    COLOR_COOL,
    COLOR_CPU,
    COLOR_DIVIDER,
    COLOR_GPU,
    COLOR_HOT,
    COLOR_MUTED,
    COLOR_TEXT,
    COLOR_TRACK,
    COLOR_WARN,
    LogoDashboard,
    _blend_rgb,
    _format_int,
    _load_color,
    _temp_color,
)
from .diy import CustomLayoutRenderer, load_layout, make_template_layout
from .metrics import SystemMetrics
from .render import load_font

SIZE = 480
CENTER = SIZE / 2.0
_WEEKDAYS = ("MON", "TUE", "WED", "THU", "FRI", "SAT", "SUN")

PRESETS: list[dict[str, Any]] = [
    {
        "id": "logo_carousel",
        "name": "品牌徽标轮播",
        "en_name": "Omarchy Logo Carousel",
        "description": "上半区展示品牌徽标与柔光扫光，下半区平滑轮播 CPU / GPU / 温度面板（支持 18 FPS 局部刷新）",
        "tags": ["轮播动画", "局部高刷", "经典布局"],
    },
    {
        "id": "dual_arc_cockpit",
        "name": "双弧仪表驾驶舱",
        "en_name": "Dual-Arc Cockpit",
        "description": "左右对称 CPU / GPU 双弧形转速表 + 顶部实时时钟 + 中央双温度核心读数 + 底部内存与功耗条",
        "tags": ["双弧仪表", "全览同屏", "实时时钟"],
    },
    {
        "id": "cyber_hud_grid",
        "name": "赛博四象限矩阵",
        "en_name": "Cyber HUD Telemetry",
        "description": "战术刻度外环 + 2×2 暗色玻璃数据卡片（CPU/GPU/内存/功耗频率）+ 底部双曲线实时负载波形图",
        "tags": ["四象限卡片", "实时波形", "极客风"],
    },
]

PRESET_IDS = tuple(item["id"] for item in PRESETS)


def _draw_arc_capped(
    draw: ImageDraw.ImageDraw,
    cx: float,
    cy: float,
    radius: float,
    thickness: int,
    start_deg: float,
    end_deg: float,
    color: tuple[int, int, int] | tuple[int, int, int, int],
) -> None:
    if end_deg - start_deg < 0.4:
        return
    box = (cx - radius, cy - radius, cx + radius, cy + radius)
    draw.arc(box, start=start_deg, end=end_deg, fill=color, width=thickness)
    cap_r = max(1.0, thickness / 2.0 - 0.6)
    mid_r = radius - thickness / 2.0
    for deg in (start_deg, end_deg):
        rad = math.radians(deg)
        px = cx + mid_r * math.cos(rad)
        py = cy + mid_r * math.sin(rad)
        draw.ellipse((px - cap_r, py - cap_r, px + cap_r, py + cap_r), fill=color)


def _draw_value_unit(
    draw: ImageDraw.ImageDraw,
    cx: float,
    baseline_y: float,
    value_text: str,
    unit_text: str,
    value_size: int,
    unit_size: int,
    value_color: tuple[int, int, int],
    unit_color: tuple[int, int, int],
    gap: int = 3,
) -> None:
    vf = load_font(value_size, "mono_bold")
    uf = load_font(unit_size, "mono_bold")
    vb = draw.textbbox((0, 0), value_text, font=vf, anchor="ls")
    ub = draw.textbbox((0, 0), unit_text, font=uf, anchor="ls")
    vw = vb[2] - vb[0]
    uw = ub[2] - ub[0]
    start_x = cx - (vw + gap + uw) / 2.0
    draw.text((start_x - vb[0], baseline_y), value_text, font=vf, fill=value_color, anchor="ls")
    draw.text((start_x + vw + gap - ub[0], baseline_y), unit_text, font=uf, fill=unit_color, anchor="ls")


class DualArcCockpitStyle:
    """Preset 2: Symmetric dual semicircular CPU/GPU arc cockpit with clock & dual temp readouts."""

    style_id = "dual_arc_cockpit"

    def __init__(self):
        self._base = self._build_base()

    @staticmethod
    def _build_base() -> Image.Image:
        yy, xx = np.mgrid[0:SIZE, 0:SIZE].astype(np.float32)
        dist = np.hypot(xx - (CENTER - 0.5), yy - (CENTER - 0.5))
        t = np.clip(dist / 240.0, 0.0, 1.0)[..., None]
        center_rgb = np.array([15.0, 25.0, 36.0], dtype=np.float32)
        edge_rgb = np.array([7.0, 11.0, 17.0], dtype=np.float32)
        bg = center_rgb * (1.0 - t) + edge_rgb * t

        # Subtle outer circular dial ring
        ring_dist = np.abs(dist - 227.5)
        ring_alpha = np.clip(1.8 - ring_dist, 0.0, 1.0)[..., None] * 0.65
        ring_rgb = np.array([34.0, 56.0, 74.0], dtype=np.float32)
        bg = bg * (1.0 - ring_alpha) + ring_rgb * ring_alpha

        img = Image.fromarray(np.clip(bg, 0, 255).astype(np.uint8), "RGB")
        draw = ImageDraw.Draw(img)

        # Precision radial tick marks along both left & right gauge arcs
        for deg in list(range(128, 233, 5)) + list(range(308, 413, 5)):
            rad = math.radians(deg % 360)
            major = ((deg - 128) % 25 == 0) if deg <= 233 else ((deg - 308) % 25 == 0)
            r_out = 219.0
            r_in = 209.0 if major else 214.0
            color = (0x3D, 0x5B, 0x73) if major else (0x1F, 0x33, 0x45)
            draw.line(
                (CENTER + r_in * math.cos(rad), CENTER + r_in * math.sin(rad),
                 CENTER + r_out * math.cos(rad), CENTER + r_out * math.sin(rad)),
                fill=color,
                width=2 if major else 1,
            )

        # Static arc tracks (Left: 128..232, Right: 308..412)
        _draw_arc_capped(draw, CENTER, CENTER, 203.0, 15, 128.0, 232.0, (0x17, 0x26, 0x35))
        _draw_arc_capped(draw, CENTER, CENTER, 203.0, 15, 308.0, 412.0, (0x17, 0x26, 0x35))

        # Horizontal structural accent hairlines separating header / core / footer
        draw.rounded_rectangle((146, 134, 334, 136), radius=1, fill=(0x20, 0x34, 0x47))
        draw.rounded_rectangle((128, 316, 352, 318), radius=1, fill=(0x20, 0x34, 0x47))
        draw.rounded_rectangle((239, 158, 241, 298), radius=1, fill=(0x20, 0x34, 0x47))
        return img

    def frame_key(self, metrics: SystemMetrics, now: datetime | None = None) -> tuple:
        now = now or datetime.now()
        return (
            self.style_id,
            now.strftime("%H:%M:%d"),
            _format_int(metrics.cpu_load),
            _format_int(metrics.gpu_load),
            _format_int(metrics.cpu_temp),
            _format_int(metrics.gpu_temp),
            _format_int(metrics.ram_percent),
            _format_int(metrics.gpu_power_w or metrics.cpu_power_w),
            metrics.pump_rpm,
        )

    def render(self, metrics: SystemMetrics, history: dict[str, list[float]] | None = None,
               now: datetime | None = None) -> Image.Image:
        del history
        now = now or datetime.now()
        img = self._base.copy()
        draw = ImageDraw.Draw(img)

        cpu_c = _load_color(metrics.cpu_load, COLOR_CPU, warn_at=70.0, hot_at=85.0)
        gpu_c = _load_color(metrics.gpu_load, COLOR_GPU, warn_at=75.0, hot_at=90.0)
        cpu_tc = _temp_color(metrics.cpu_temp)
        gpu_tc = _temp_color(metrics.gpu_temp)

        # Left arc (CPU load): climbs bottom-left (128°) clockwise up toward top-left (232°)
        if metrics.cpu_load is not None:
            frac = max(0.0, min(1.0, metrics.cpu_load / 100.0))
            if frac > 0.005:
                _draw_arc_capped(draw, CENTER, CENTER, 203.0, 15, 128.0, 128.0 + 104.0 * frac, cpu_c)

        # Right arc (GPU load): climbs bottom-right (412°/52°) counter-clockwise up toward top-right (308°)
        if metrics.gpu_load is not None:
            frac = max(0.0, min(1.0, metrics.gpu_load / 100.0))
            if frac > 0.005:
                _draw_arc_capped(draw, CENTER, CENTER, 203.0, 15, 412.0 - 104.0 * frac, 412.0, gpu_c)

        # Top clock & date header
        draw.text((CENTER, 76), now.strftime("%H:%M"), font=load_font(42, "mono_bold"), fill=COLOR_TEXT, anchor="mm")
        date_label = f"{now.strftime('%m-%d')} · {_WEEKDAYS[now.weekday()]}"
        draw.text((CENTER, 114), date_label, font=load_font(15, "mono_bold"), fill=COLOR_MUTED, anchor="mm")

        # Center left (CPU) & right (GPU) hero telemetry columns
        cols = (
            (158.0, "CPU", metrics.cpu_temp, cpu_tc, metrics.cpu_load, cpu_c),
            (322.0, "GPU", metrics.gpu_temp, gpu_tc, metrics.gpu_load, gpu_c),
        )
        badge_font = load_font(16, "mono_bold")
        sub_font = load_font(17, "mono_bold")
        for cx, label, temp, t_color, load, l_color in cols:
            # Pill badge
            border = _blend_rgb((12, 20, 29), l_color, 0.65)
            draw.rounded_rectangle(
                (round(cx) - 34, 156, round(cx) + 34, 182),
                radius=13,
                fill=(0x14, 0x22, 0x30),
                outline=border,
                width=1,
            )
            draw.text((cx, 169), label, font=badge_font, fill=l_color, anchor="mm")

            # Big temperature readout
            _draw_value_unit(
                draw,
                cx=cx,
                baseline_y=248,
                value_text=_format_int(temp),
                unit_text="°C",
                value_size=50,
                unit_size=22,
                value_color=COLOR_TEXT,
                unit_color=t_color,
                gap=2,
            )

            # Load sub-line
            load_str = f"LOAD {_format_int(load)}%"
            draw.text((cx, 282), load_str, font=sub_font, fill=l_color, anchor="mm")

        # Bottom telemetry capsule: RAM bar + secondary sensor (GPU PWR / CPU PWR / PUMP)
        ram_pct = metrics.ram_percent
        ram_color = _load_color(ram_pct, (0xBB, 0x9A, 0xF7), warn_at=75.0, hot_at=90.0)
        draw.rounded_rectangle((128, 334, 352, 398), radius=18, fill=(0x11, 0x1D, 0x2A), outline=(0x21, 0x35, 0x48), width=1)

        info_font = load_font(15, "mono_bold")
        ram_text = f"RAM {_format_int(ram_pct)}%"
        if metrics.gpu_power_w is not None:
            sec_text = f"GPU {round(metrics.gpu_power_w)}W"
            sec_color = COLOR_GPU
        elif metrics.cpu_power_w is not None:
            sec_text = f"CPU {round(metrics.cpu_power_w)}W"
            sec_color = COLOR_CPU
        elif metrics.pump_rpm is not None:
            sec_text = f"PUMP {metrics.pump_rpm}R"
            sec_color = COLOR_COOL
        else:
            sec_text = f"DISK {_format_int(metrics.disk_percent)}%"
            sec_color = COLOR_MUTED

        draw.text((146, 354), ram_text, font=info_font, fill=ram_color, anchor="lm")
        draw.text((334, 354), sec_text, font=info_font, fill=sec_color, anchor="rm")

        # Mini RAM progress bar inside footer capsule
        bx0, by0, bw, bh = 146, 374, 188, 9
        draw.rounded_rectangle((bx0, by0, bx0 + bw, by0 + bh), radius=4, fill=COLOR_TRACK)
        if ram_pct is not None and ram_pct > 0:
            fw = max(bh, round(bw * max(0.0, min(1.0, ram_pct / 100.0))))
            draw.rounded_rectangle((bx0, by0, bx0 + fw, by0 + bh), radius=4, fill=ram_color)

        # Tiny status indicator at bottom tip
        draw.text((CENTER, 416), "SAMA COCKPIT", font=load_font(11, "mono_bold"), fill=(0x4E, 0x67, 0x7D), anchor="mm")
        return img


class CyberHudGridStyle:
    """Preset 3: Tactical segmented circular HUD + 2x2 dark-glass data cards + dual-line sparkline."""

    style_id = "cyber_hud_grid"

    def __init__(self):
        self._base = self._build_base()

    @staticmethod
    def _build_base() -> Image.Image:
        img = Image.new("RGB", (SIZE, SIZE), (0x0A, 0x0E, 0x14))
        draw = ImageDraw.Draw(img)

        # Subtle tactical circular grid
        draw.ellipse((14, 14, 466, 466), outline=(0x19, 0x2B, 0x3C), width=2)
        draw.ellipse((24, 24, 456, 456), outline=(0x13, 0x20, 0x2D), width=1)

        # 4 glowing neon quadrant accents on outer ring
        quadrants = (
            (235, 305, (0x7D, 0xCF, 0xFF)),  # Top cyan
            (325, 395, (0x9E, 0xCE, 0x6A)),  # Right green
            (55, 125, (0xBB, 0x9A, 0xF7)),   # Bottom purple
            (145, 215, (0xFF, 0x9E, 0x64)),  # Left orange
        )
        for start, end, color in quadrants:
            _draw_arc_capped(draw, CENTER, CENTER, 226.0, 4, float(start), float(end), color)

        # Fine degree markers around perimeter
        for deg in range(0, 360, 15):
            rad = math.radians(deg)
            r_out = 219.0
            r_in = 214.0 if deg % 45 == 0 else 216.5
            draw.line(
                (CENTER + r_in * math.cos(rad), CENTER + r_in * math.sin(rad),
                 CENTER + r_out * math.cos(rad), CENTER + r_out * math.sin(rad)),
                fill=(0x2C, 0x45, 0x5C),
                width=1,
            )

        # 2x2 card containers (strictly inside circular safe radius)
        cards = (
            (80, 118, 234, 198, (0x26, 0x4A, 0x3B)),
            (246, 118, 400, 198, (0x22, 0x43, 0x5C)),
            (80, 208, 234, 288, (0x3D, 0x2F, 0x5C)),
            (246, 208, 400, 288, (0x54, 0x3B, 0x28)),
        )
        for x0, y0, x1, y1, border in cards:
            draw.rounded_rectangle((x0, y0, x1, y1), radius=12, fill=(0x11, 0x19, 0x23), outline=border, width=1)

        # Bottom sparkline container
        draw.rounded_rectangle((106, 302, 374, 394), radius=12, fill=(0x0F, 0x17, 0x20), outline=(0x21, 0x38, 0x4D), width=1)
        for frac in (0.33, 0.66):
            gy = round(324 + 62 * frac)
            draw.line((116, gy, 364, gy), fill=(0x18, 0x27, 0x36), width=1)
        return img

    def frame_key(self, metrics: SystemMetrics, now: datetime | None = None) -> tuple:
        now = now or datetime.now()
        return (
            self.style_id,
            now.strftime("%H:%M:%S"),
            _format_int(metrics.cpu_load),
            _format_int(metrics.gpu_load),
            _format_int(metrics.cpu_temp),
            _format_int(metrics.gpu_temp),
            _format_int(metrics.ram_percent),
            _format_int(metrics.gpu_power_w or metrics.cpu_power_w),
            _format_int(metrics.cpu_clock_mhz),
        )

    @staticmethod
    def _draw_card(
        draw: ImageDraw.ImageDraw,
        x0: int,
        y0: int,
        x1: int,
        y1: int,
        title: str,
        right_tag: str,
        right_color: tuple[int, int, int],
        main_val: str,
        unit: str,
        accent: tuple[int, int, int],
        progress: float | None,
    ) -> None:
        lbl_font = load_font(13, "mono_bold")
        draw.text((x0 + 12, y0 + 16), title, font=lbl_font, fill=COLOR_MUTED, anchor="lm")
        draw.text((x1 - 12, y0 + 16), right_tag, font=lbl_font, fill=right_color, anchor="rm")

        vf = load_font(30, "mono_bold")
        uf = load_font(15, "mono_bold")
        vb = draw.textbbox((0, 0), main_val, font=vf, anchor="ls")
        vw = vb[2] - vb[0]
        base_y = y0 + 57
        draw.text((x0 + 12 - vb[0], base_y), main_val, font=vf, fill=COLOR_TEXT, anchor="ls")
        draw.text((x0 + 12 + vw + 3, base_y), unit, font=uf, fill=accent, anchor="ls")

        # Bottom mini progress bar
        bx0, by0, bw, bh = x0 + 12, y1 - 13, (x1 - x0) - 24, 6
        draw.rounded_rectangle((bx0, by0, bx0 + bw, by0 + bh), radius=3, fill=COLOR_TRACK)
        if progress is not None and progress > 0.0:
            fw = max(bh, round(bw * max(0.0, min(1.0, progress))))
            draw.rounded_rectangle((bx0, by0, bx0 + fw, by0 + bh), radius=3, fill=accent)

    def render(self, metrics: SystemMetrics, history: dict[str, list[float]] | None = None,
               now: datetime | None = None) -> Image.Image:
        now = now or datetime.now()
        history = history or {}
        img = self._base.copy()
        draw = ImageDraw.Draw(img)

        # Header live clock & status pill
        draw.text((CENTER, 66), "SYSTEM TELEMETRY", font=load_font(12, "mono_bold"), fill=COLOR_MUTED, anchor="mm")
        draw.text((CENTER, 92), now.strftime("%H:%M:%S"), font=load_font(26, "mono_bold"), fill=COLOR_GPU, anchor="mm")

        # Card 1: CPU
        cpu_c = _load_color(metrics.cpu_load, COLOR_CPU, 70.0, 85.0)
        self._draw_card(
            draw, 80, 118, 234, 198,
            title="CPU",
            right_tag=f"{_format_int(metrics.cpu_temp)}°C",
            right_color=_temp_color(metrics.cpu_temp),
            main_val=_format_int(metrics.cpu_load),
            unit="%",
            accent=cpu_c,
            progress=None if metrics.cpu_load is None else metrics.cpu_load / 100.0,
        )

        # Card 2: GPU
        gpu_c = _load_color(metrics.gpu_load, COLOR_GPU, 75.0, 90.0)
        self._draw_card(
            draw, 246, 118, 400, 198,
            title="GPU",
            right_tag=f"{_format_int(metrics.gpu_temp)}°C",
            right_color=_temp_color(metrics.gpu_temp),
            main_val=_format_int(metrics.gpu_load),
            unit="%",
            accent=gpu_c,
            progress=None if metrics.gpu_load is None else metrics.gpu_load / 100.0,
        )

        # Card 3: RAM
        ram_c = _load_color(metrics.ram_percent, (0xBB, 0x9A, 0xF7), 75.0, 90.0)
        ram_tag = f"{metrics.ram_used_gb:.1f}G" if metrics.ram_used_gb is not None else "--G"
        self._draw_card(
            draw, 80, 208, 234, 288,
            title="RAM",
            right_tag=ram_tag,
            right_color=(0xBB, 0x9A, 0xF7),
            main_val=_format_int(metrics.ram_percent),
            unit="%",
            accent=ram_c,
            progress=None if metrics.ram_percent is None else metrics.ram_percent / 100.0,
        )

        # Card 4: Dynamic Power / Clock / Pump
        pwr_accent = (0xFF, 0x9E, 0x64)
        if metrics.gpu_power_w is not None:
            c4_title = "GPU PWR"
            c4_tag = f"{round(metrics.gpu_clock_mhz)}M" if metrics.gpu_clock_mhz else "LIVE"
            c4_val = f"{round(metrics.gpu_power_w)}"
            c4_unit = "W"
            c4_prog = min(1.0, metrics.gpu_power_w / 300.0)
        elif metrics.cpu_power_w is not None:
            c4_title = "CPU PWR"
            c4_tag = f"{metrics.cpu_clock_mhz / 1000:.1f}G" if metrics.cpu_clock_mhz else "RAPL"
            c4_val = f"{round(metrics.cpu_power_w)}"
            c4_unit = "W"
            c4_prog = min(1.0, metrics.cpu_power_w / 200.0)
        elif metrics.cpu_clock_mhz is not None:
            c4_title = "CPU CLK"
            c4_tag = f"DISK {_format_int(metrics.disk_percent)}%"
            c4_val = f"{metrics.cpu_clock_mhz / 1000:.1f}"
            c4_unit = "GHz"
            c4_prog = min(1.0, metrics.cpu_clock_mhz / 5500.0)
        else:
            c4_title = "DISK"
            c4_tag = "ROOT"
            c4_val = _format_int(metrics.disk_percent)
            c4_unit = "%"
            c4_prog = None if metrics.disk_percent is None else metrics.disk_percent / 100.0

        self._draw_card(
            draw, 246, 208, 400, 288,
            title=c4_title,
            right_tag=c4_tag,
            right_color=pwr_accent,
            main_val=c4_val,
            unit=c4_unit,
            accent=pwr_accent,
            progress=c4_prog,
        )

        # Bottom dual-line sparkline chart (CPU green + GPU cyan)
        legend_font = load_font(11, "mono_bold")
        draw.text((118, 314), "LOAD TREND", font=legend_font, fill=COLOR_MUTED, anchor="lm")
        draw.ellipse((270, 311, 276, 317), fill=COLOR_CPU)
        draw.text((280, 314), "CPU", font=legend_font, fill=COLOR_CPU, anchor="lm")
        draw.ellipse((322, 311, 328, 317), fill=COLOR_GPU)
        draw.text((332, 314), "GPU", font=legend_font, fill=COLOR_GPU, anchor="lm")

        gx0, gy0, gx1, gy1 = 116, 326, 364, 386
        gw = gx1 - gx0
        gh = gy1 - gy0

        for key, current_val, line_color in (
            ("gpu_load", metrics.gpu_load, COLOR_GPU),
            ("cpu_load", metrics.cpu_load, COLOR_CPU),
        ):
            series = list(history.get(key) or [])
            if not series and current_val is not None:
                series = [current_val, current_val]
            if len(series) == 1:
                series = [series[0], series[0]]
            if series:
                series = series[-40:]
                pts = [
                    (
                        gx0 + round(i * gw / max(1, len(series) - 1)),
                        gy1 - round(gh * max(0.0, min(100.0, v)) / 100.0),
                    )
                    for i, v in enumerate(series)
                ]
                draw.line(pts, fill=line_color, width=2)

        return img


def build_style_renderer(
    style_id: str,
    *,
    logo_path: Path | None = None,
    custom_layout_id: str | None = None,
    custom_layout_data: dict[str, Any] | None = None,
    project_root: Path = PROJECT_ROOT,
    layouts_dir: Path = LAYOUTS_DIR,
):
    """Build the appropriate renderer object for a preset or custom DIY style."""
    if style_id == "logo_carousel":
        resolved_logo = logo_path or resolve_project_path("assets/about-logo.png", project_root)
        if resolved_logo is None or not resolved_logo.exists():
            raise FileNotFoundError(f"Logo 文件不存在：{resolved_logo}")
        return LogoDashboard(resolved_logo)
    if style_id == "dual_arc_cockpit":
        return DualArcCockpitStyle()
    if style_id == "cyber_hud_grid":
        return CyberHudGridStyle()
    if style_id == "custom":
        layout = custom_layout_data
        if layout is None and custom_layout_id:
            layout = load_layout(custom_layout_id, layouts_dir)
        if layout is None:
            layout = make_template_layout("starter")
        return CustomLayoutRenderer(layout, project_root=project_root)
    raise ValueError(f"未知样式：{style_id}")
