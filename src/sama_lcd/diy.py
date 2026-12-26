"""Custom DIY 480x480 circular LCD layout schema, persistence, templates, and Pillow renderer."""

from __future__ import annotations

import copy
from datetime import datetime
import json
import math
import os
from pathlib import Path
import re
import tempfile
from typing import Any

import numpy as np
from PIL import Image, ImageDraw

from .config import LAYOUTS_DIR, PROJECT_ROOT, UPLOADS_DIR, resolve_project_path
from .metrics import SystemMetrics
from .render import load_font

SIZE = 480
CENTER = SIZE / 2.0

_WEEKDAYS_ZH = ("周一", "周二", "周三", "周四", "周五", "周六", "周日")
_WEEKDAYS_EN = ("MON", "TUE", "WED", "THU", "FRI", "SAT", "SUN")

METRIC_SOURCES: list[dict[str, Any]] = [
    {"id": "cpu_load", "label": "CPU 使用率", "unit": "%", "min": 0, "max": 100, "kind": "load"},
    {"id": "cpu_temp", "label": "CPU 温度", "unit": "°C", "min": 20, "max": 95, "kind": "temp"},
    {"id": "gpu_load", "label": "GPU 使用率", "unit": "%", "min": 0, "max": 100, "kind": "load"},
    {"id": "gpu_temp", "label": "GPU 温度", "unit": "°C", "min": 20, "max": 95, "kind": "temp"},
    {"id": "ram_percent", "label": "内存使用率", "unit": "%", "min": 0, "max": 100, "kind": "load"},
    {"id": "ram_used_gb", "label": "已用内存", "unit": "GB", "min": 0, "max": 64, "kind": "value"},
    {"id": "cpu_power_w", "label": "CPU 功耗", "unit": "W", "min": 0, "max": 250, "kind": "value"},
    {"id": "gpu_power_w", "label": "GPU 功耗", "unit": "W", "min": 0, "max": 350, "kind": "value"},
    {"id": "gpu_clock_mhz", "label": "GPU 频率", "unit": "MHz", "min": 0, "max": 3000, "kind": "value"},
    {"id": "gpu_mem_percent", "label": "显存占用", "unit": "%", "min": 0, "max": 100, "kind": "load"},
    {"id": "cpu_clock_mhz", "label": "CPU 频率", "unit": "GHz", "min": 0, "max": 6, "kind": "ghz"},
    {"id": "pump_rpm", "label": "水泵转速", "unit": "RPM", "min": 0, "max": 3500, "kind": "value"},
    {"id": "disk_percent", "label": "磁盘占用", "unit": "%", "min": 0, "max": 100, "kind": "load"},
    {"id": "time_hm", "label": "当前时间 (HH:MM)", "unit": "", "min": 0, "max": 100, "kind": "text"},
    {"id": "time_hms", "label": "当前时间 (HH:MM:SS)", "unit": "", "min": 0, "max": 100, "kind": "text"},
    {"id": "date_md", "label": "日期 (MM-DD)", "unit": "", "min": 0, "max": 100, "kind": "text"},
    {"id": "date_ymd", "label": "日期 (YYYY-MM-DD)", "unit": "", "min": 0, "max": 100, "kind": "text"},
    {"id": "weekday", "label": "星期 (MON..SUN)", "unit": "", "min": 0, "max": 100, "kind": "text"},
]

METRIC_SOURCE_MAP = {item["id"]: item for item in METRIC_SOURCES}

COLOR_COOL = (0x7D, 0xCF, 0xFF)
COLOR_OK = (0x9E, 0xCE, 0x6A)
COLOR_WARN = (0xE0, 0xAF, 0x68)
COLOR_HOT = (0xF7, 0x76, 0x8E)


def parse_color(value: Any, default: tuple[int, int, int] = (240, 246, 252)) -> tuple[int, int, int]:
    if isinstance(value, (tuple, list)) and len(value) >= 3:
        return (
            max(0, min(255, int(value[0]))),
            max(0, min(255, int(value[1]))),
            max(0, min(255, int(value[2]))),
        )
    if isinstance(value, str):
        text = value.strip().lstrip("#")
        if len(text) == 3:
            text = "".join(ch * 2 for ch in text)
        if len(text) >= 6:
            try:
                return (int(text[0:2], 16), int(text[2:4], 16), int(text[4:6], 16))
            except ValueError:
                pass
    return default


def parse_rgba(value: Any, opacity: float = 1.0, default: tuple[int, int, int] = (240, 246, 252)) -> tuple[int, int, int, int]:
    r, g, b = parse_color(value, default)
    a = max(0, min(255, int(round(max(0.0, min(1.0, float(opacity))) * 255))))
    return (r, g, b, a)


def sanitize_layout_id(raw: str) -> str:
    slug = re.sub(r"[^a-zA-Z0-9_-]+", "-", (raw or "").strip().lower()).strip("-_")
    return slug[:48] or "custom-diy"


def resolve_metric_value(source: str, metrics: SystemMetrics, now: datetime | None = None) -> tuple[float | None, str]:
    """Return (numeric_value_or_None, formatted_display_string_without_unit)."""
    now = now or datetime.now()
    if source == "time_hm":
        return None, now.strftime("%H:%M")
    if source == "time_hms":
        return None, now.strftime("%H:%M:%S")
    if source == "date_md":
        return None, now.strftime("%m-%d")
    if source == "date_ymd":
        return None, now.strftime("%Y-%m-%d")
    if source == "weekday":
        return None, _WEEKDAYS_EN[now.weekday()]
    if source == "cpu_clock_mhz":
        raw = metrics.cpu_clock_mhz
        if raw is None:
            return None, "--"
        ghz = raw / 1000.0
        return ghz, f"{ghz:.1f}"

    raw = getattr(metrics, source, None)
    if raw is None:
        return None, "--"
    if isinstance(raw, (int, float)):
        num = float(raw)
        if source == "ram_used_gb":
            return num, f"{num:.1f}"
        return num, f"{round(num):.0f}"
    return None, str(raw)


def dynamic_metric_color(source: str, numeric: float | None, fallback: tuple[int, int, int]) -> tuple[int, int, int]:
    if numeric is None:
        return fallback
    meta = METRIC_SOURCE_MAP.get(source, {})
    kind = meta.get("kind")
    if kind == "temp":
        if numeric >= 80.0:
            return COLOR_HOT
        if numeric >= 65.0:
            return COLOR_WARN
        if numeric >= 45.0:
            return COLOR_OK
        return COLOR_COOL
    if kind == "load":
        if numeric >= 85.0:
            return COLOR_HOT
        if numeric >= 65.0:
            return COLOR_WARN
        return fallback
    return fallback


def normalize_layout(raw: dict[str, Any] | None) -> dict[str, Any]:
    data = copy.deepcopy(raw) if isinstance(raw, dict) else {}
    layout_id = sanitize_layout_id(str(data.get("id") or data.get("name") or "my-diy"))
    canvas = dict(data.get("canvas") or {})
    normalized_canvas = {
        "background_color": str(canvas.get("background_color") or "#0E1621"),
        "background_image": str(canvas["background_image"]) if canvas.get("background_image") else None,
        "background_opacity": max(0.0, min(1.0, float(canvas.get("background_opacity", 0.45)))),
        "bezel_style": str(canvas.get("bezel_style") or "double")
        if str(canvas.get("bezel_style") or "double") in ("none", "single", "double", "ticks", "neon")
        else "double",
        "bezel_color": str(canvas.get("bezel_color") or "#3D654F"),
        "bezel_width": max(1, min(14, int(canvas.get("bezel_width", 4)))),
        "clip_circle": bool(canvas.get("clip_circle", True)),
    }
    elements = []
    for idx, elem in enumerate(data.get("elements") or []):
        if not isinstance(elem, dict):
            continue
        etype = str(elem.get("type") or "text")
        if etype not in ("text", "metric", "bar", "arc", "sparkline", "image", "shape", "clock"):
            continue
        item = dict(elem)
        item["id"] = str(item.get("id") or f"{etype}_{idx + 1}")
        item["type"] = etype
        item["x"] = int(round(float(item.get("x", 240))))
        item["y"] = int(round(float(item.get("y", 240))))
        item["visible"] = bool(item.get("visible", True))
        item["opacity"] = max(0.05, min(1.0, float(item.get("opacity", 1.0))))
        elements.append(item)

    return {
        "id": layout_id,
        "name": str(data.get("name") or layout_id).strip()[:64] or layout_id,
        "description": str(data.get("description") or "").strip()[:160],
        "canvas": normalized_canvas,
        "elements": elements,
    }


def make_template_layout(template_id: str = "starter") -> dict[str, Any]:
    """Return a clean editable DIY layout starter (blank or inspired by built-in presets)."""
    if template_id == "blank":
        return normalize_layout({
            "id": "custom-blank",
            "name": "空白画布",
            "description": "从零开始自由组合元素",
            "canvas": {
                "background_color": "#0D141D",
                "background_image": None,
                "background_opacity": 0.45,
                "bezel_style": "double",
                "bezel_color": "#7DCFFF",
                "bezel_width": 4,
                "clip_circle": True,
            },
            "elements": [
                {
                    "id": "title_1",
                    "type": "text",
                    "x": 240,
                    "y": 140,
                    "text": "MY SAMA LCD",
                    "font_size": 24,
                    "font_style": "mono_bold",
                    "color": "#7DCFFF",
                    "align": "center",
                    "bg_pill": True,
                },
                {
                    "id": "cpu_temp_1",
                    "type": "metric",
                    "x": 240,
                    "y": 240,
                    "source": "cpu_temp",
                    "label": "CPU",
                    "font_size": 64,
                    "unit_size": 28,
                    "font_style": "mono_bold",
                    "color": "#F0F6FC",
                    "accent_color": "#9ECE6A",
                    "dynamic_color": True,
                    "show_unit": True,
                    "align": "center",
                },
            ],
        })

    if template_id == "dual_arc_cockpit":
        return normalize_layout({
            "id": "diy-cockpit",
            "name": "DIY 双弧仪表",
            "description": "基于双弧驾驶舱的可编辑模板",
            "canvas": {
                "background_color": "#091018",
                "bezel_style": "ticks",
                "bezel_color": "#264158",
                "bezel_width": 3,
                "clip_circle": True,
            },
            "elements": [
                {
                    "id": "arc_cpu",
                    "type": "arc",
                    "x": 240,
                    "y": 240,
                    "source": "cpu_load",
                    "radius": 196,
                    "thickness": 18,
                    "start_angle": 135,
                    "sweep_angle": 90,
                    "min_val": 0,
                    "max_val": 100,
                    "color": "#9ECE6A",
                    "track_color": "#182838",
                    "dynamic_color": True,
                    "show_value": False,
                },
                {
                    "id": "arc_gpu",
                    "type": "arc",
                    "x": 240,
                    "y": 240,
                    "source": "gpu_load",
                    "radius": 196,
                    "thickness": 18,
                    "start_angle": 315,
                    "sweep_angle": 90,
                    "min_val": 0,
                    "max_val": 100,
                    "color": "#7DCFFF",
                    "track_color": "#182838",
                    "dynamic_color": True,
                    "show_value": False,
                },
                {
                    "id": "clock_top",
                    "type": "metric",
                    "x": 240,
                    "y": 96,
                    "source": "time_hm",
                    "font_size": 42,
                    "font_style": "mono_bold",
                    "color": "#F0F6FC",
                    "accent_color": "#7DCFFF",
                    "show_unit": False,
                    "align": "center",
                },
                {
                    "id": "lbl_cpu",
                    "type": "text",
                    "x": 164,
                    "y": 176,
                    "text": "CPU",
                    "font_size": 16,
                    "font_style": "mono_bold",
                    "color": "#9ECE6A",
                    "align": "center",
                    "bg_pill": True,
                },
                {
                    "id": "val_cpu_temp",
                    "type": "metric",
                    "x": 164,
                    "y": 234,
                    "source": "cpu_temp",
                    "font_size": 46,
                    "unit_size": 20,
                    "font_style": "mono_bold",
                    "color": "#F0F6FC",
                    "accent_color": "#9ECE6A",
                    "dynamic_color": True,
                    "show_unit": True,
                    "align": "center",
                },
                {
                    "id": "lbl_gpu",
                    "type": "text",
                    "x": 316,
                    "y": 176,
                    "text": "GPU",
                    "font_size": 16,
                    "font_style": "mono_bold",
                    "color": "#7DCFFF",
                    "align": "center",
                    "bg_pill": True,
                },
                {
                    "id": "val_gpu_temp",
                    "type": "metric",
                    "x": 316,
                    "y": 234,
                    "source": "gpu_temp",
                    "font_size": 46,
                    "unit_size": 20,
                    "font_style": "mono_bold",
                    "color": "#F0F6FC",
                    "accent_color": "#7DCFFF",
                    "dynamic_color": True,
                    "show_unit": True,
                    "align": "center",
                },
                {
                    "id": "bar_ram",
                    "type": "bar",
                    "x": 240,
                    "y": 344,
                    "source": "ram_percent",
                    "width": 200,
                    "height": 12,
                    "min_val": 0,
                    "max_val": 100,
                    "color": "#BB9AF7",
                    "track_color": "#1B2A39",
                    "dynamic_color": True,
                },
                {
                    "id": "lbl_ram",
                    "type": "metric",
                    "x": 240,
                    "y": 374,
                    "source": "ram_percent",
                    "prefix": "RAM ",
                    "font_size": 20,
                    "unit_size": 15,
                    "font_style": "mono_bold",
                    "color": "#C8D6E5",
                    "accent_color": "#BB9AF7",
                    "show_unit": True,
                    "align": "center",
                },
            ],
        })

    if template_id == "cyber_hud_grid":
        return normalize_layout({
            "id": "diy-cyber-hud",
            "name": "DIY 赛博矩阵",
            "description": "基于赛博四象限的可编辑模板",
            "canvas": {
                "background_color": "#0A0E14",
                "bezel_style": "neon",
                "bezel_color": "#7DCFFF",
                "bezel_width": 3,
                "clip_circle": True,
            },
            "elements": [
                {
                    "id": "hud_time",
                    "type": "metric",
                    "x": 240,
                    "y": 78,
                    "source": "time_hms",
                    "font_size": 28,
                    "font_style": "mono_bold",
                    "color": "#7DCFFF",
                    "show_unit": False,
                    "align": "center",
                },
                {
                    "id": "card_tl",
                    "type": "shape",
                    "shape": "rect",
                    "x": 158,
                    "y": 168,
                    "width": 148,
                    "height": 84,
                    "fill_color": "#121C27",
                    "border_color": "#26445A",
                    "border_width": 1,
                    "radius": 12,
                },
                {
                    "id": "card_tr",
                    "type": "shape",
                    "shape": "rect",
                    "x": 322,
                    "y": 168,
                    "width": 148,
                    "height": 84,
                    "fill_color": "#121C27",
                    "border_color": "#26445A",
                    "border_width": 1,
                    "radius": 12,
                },
                {
                    "id": "cpu_val",
                    "type": "metric",
                    "x": 158,
                    "y": 166,
                    "source": "cpu_temp",
                    "prefix": "CPU ",
                    "font_size": 28,
                    "unit_size": 16,
                    "font_style": "mono_bold",
                    "color": "#F0F6FC",
                    "accent_color": "#9ECE6A",
                    "dynamic_color": True,
                    "show_unit": True,
                    "align": "center",
                },
                {
                    "id": "gpu_val",
                    "type": "metric",
                    "x": 322,
                    "y": 166,
                    "source": "gpu_temp",
                    "prefix": "GPU ",
                    "font_size": 28,
                    "unit_size": 16,
                    "font_style": "mono_bold",
                    "color": "#F0F6FC",
                    "accent_color": "#7DCFFF",
                    "dynamic_color": True,
                    "show_unit": True,
                    "align": "center",
                },
                {
                    "id": "spark_cpu",
                    "type": "sparkline",
                    "x": 240,
                    "y": 318,
                    "source": "cpu_load",
                    "width": 260,
                    "height": 88,
                    "line_color": "#9ECE6A",
                    "fill_color": "#244329",
                    "bg_color": "#101923",
                    "border_color": "#26445A",
                    "max_val": 100,
                },
            ],
        })

    # Default "logo_carousel" / "starter" template
    return normalize_layout({
        "id": "diy-omarchy-studio",
        "name": "DIY 极简徽标屏",
        "description": "Logo + 双指标 + 进度条自定义模板",
        "canvas": {
            "background_color": "#101922",
            "bezel_style": "double",
            "bezel_color": "#3D654F",
            "bezel_width": 4,
            "clip_circle": True,
        },
        "elements": [
            {
                "id": "logo_main",
                "type": "image",
                "x": 240,
                "y": 144,
                "path": "assets/about-logo.png",
                "width": 196,
                "height": 176,
                "keep_aspect": True,
                "circular_mask": False,
            },
            {
                "id": "divider_line",
                "type": "shape",
                "shape": "line",
                "x": 240,
                "y": 258,
                "width": 280,
                "height": 2,
                "fill_color": "#3D654F",
            },
            {
                "id": "cpu_badge",
                "type": "text",
                "x": 156,
                "y": 292,
                "text": "CPU",
                "font_size": 16,
                "font_style": "mono_bold",
                "color": "#9ECE6A",
                "align": "center",
                "bg_pill": True,
            },
            {
                "id": "cpu_temp_val",
                "type": "metric",
                "x": 156,
                "y": 344,
                "source": "cpu_temp",
                "font_size": 44,
                "unit_size": 20,
                "font_style": "mono_bold",
                "color": "#F0F6FC",
                "accent_color": "#9ECE6A",
                "dynamic_color": True,
                "show_unit": True,
                "align": "center",
            },
            {
                "id": "gpu_badge",
                "type": "text",
                "x": 324,
                "y": 292,
                "text": "GPU",
                "font_size": 16,
                "font_style": "mono_bold",
                "color": "#7DCFFF",
                "align": "center",
                "bg_pill": True,
            },
            {
                "id": "gpu_temp_val",
                "type": "metric",
                "x": 324,
                "y": 344,
                "source": "gpu_temp",
                "font_size": 44,
                "unit_size": 20,
                "font_style": "mono_bold",
                "color": "#F0F6FC",
                "accent_color": "#7DCFFF",
                "dynamic_color": True,
                "show_unit": True,
                "align": "center",
            },
            {
                "id": "cpu_load_bar",
                "type": "bar",
                "x": 240,
                "y": 398,
                "source": "cpu_load",
                "width": 220,
                "height": 10,
                "min_val": 0,
                "max_val": 100,
                "color": "#9ECE6A",
                "track_color": "#1B2A39",
                "dynamic_color": True,
            },
        ],
    })


def layout_file_path(layout_id: str, layouts_dir: Path = LAYOUTS_DIR) -> Path:
    return layouts_dir / f"{sanitize_layout_id(layout_id)}.json"


def list_layouts(layouts_dir: Path = LAYOUTS_DIR) -> list[dict[str, Any]]:
    if not layouts_dir.exists():
        return []
    result = []
    for path in sorted(layouts_dir.glob("*.json")):
        try:
            raw = json.loads(path.read_text(encoding="utf-8"))
            layout = normalize_layout(raw)
            layout["id"] = path.stem
            result.append(layout)
        except (OSError, ValueError):
            continue
    return result


def load_layout(layout_id: str, layouts_dir: Path = LAYOUTS_DIR) -> dict[str, Any] | None:
    path = layout_file_path(layout_id, layouts_dir)
    if not path.exists():
        return None
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
        layout = normalize_layout(raw)
        layout["id"] = path.stem
        return layout
    except (OSError, ValueError):
        return None


def save_layout(layout_data: dict[str, Any], layouts_dir: Path = LAYOUTS_DIR) -> dict[str, Any]:
    layout = normalize_layout(layout_data)
    layouts_dir.mkdir(parents=True, exist_ok=True)
    target = layout_file_path(layout["id"], layouts_dir)
    with tempfile.NamedTemporaryFile(
        "w",
        encoding="utf-8",
        dir=layouts_dir,
        prefix=".layout-",
        suffix=".json",
        delete=False,
    ) as stream:
        tmp = Path(stream.name)
        json.dump(layout, stream, ensure_ascii=False, indent=2)
        stream.write("\n")
    os.replace(tmp, target)
    return layout


def delete_layout(layout_id: str, layouts_dir: Path = LAYOUTS_DIR) -> bool:
    target = layout_file_path(layout_id, layouts_dir)
    if target.exists():
        target.unlink()
        return True
    return False


def list_assets(root: Path = PROJECT_ROOT, uploads_dir: Path = UPLOADS_DIR) -> list[dict[str, str]]:
    items: list[dict[str, str]] = []
    default_logo = root / "assets" / "about-logo.png"
    if default_logo.exists():
        items.append({"name": "Omarchy 默认 Logo", "path": "assets/about-logo.png", "kind": "builtin"})
    if uploads_dir.exists():
        for path in sorted(uploads_dir.iterdir()):
            if path.is_file() and path.suffix.lower() in (".png", ".jpg", ".jpeg", ".webp"):
                try:
                    rel = str(path.resolve().relative_to(root.resolve()))
                except ValueError:
                    rel = str(path)
                items.append({"name": path.name, "path": rel, "kind": "upload"})
    return items


class CustomLayoutRenderer:
    """Renders any declarative DIY JSON layout to a 480x480 RGB Pillow Image."""

    def __init__(self, layout: dict[str, Any], project_root: Path = PROJECT_ROOT):
        self.layout = normalize_layout(layout)
        self.project_root = project_root
        self._image_cache: dict[tuple[str, int, int, bool, bool], Image.Image] = {}
        self._base_rgba = self._build_base()
        self._clip_mask = self._build_circle_mask(216.0)

    def _resolve_asset(self, raw_path: str | None) -> Path | None:
        if not raw_path:
            return None
        path = resolve_project_path(raw_path, self.project_root)
        if path and path.exists() and path.is_file():
            return path
        return None

    @staticmethod
    def _build_circle_mask(radius: float) -> Image.Image:
        yy, xx = np.mgrid[0:SIZE, 0:SIZE].astype(np.float32)
        dist = np.hypot(xx - (CENTER - 0.5), yy - (CENTER - 0.5))
        alpha = np.clip((radius - dist) / 2.0 + 0.5, 0.0, 1.0) * 255.0
        return Image.fromarray(alpha.astype(np.uint8), "L")

    def _build_base(self) -> Image.Image:
        canvas_cfg = self.layout["canvas"]
        bg_rgb = parse_color(canvas_cfg["background_color"], (14, 22, 33))
        base = Image.new("RGBA", (SIZE, SIZE), (*bg_rgb, 255))

        bg_img_path = self._resolve_asset(canvas_cfg.get("background_image"))
        if bg_img_path is not None:
            try:
                with Image.open(bg_img_path) as src:
                    img = src.convert("RGBA")
                # Center-crop to square and resize to 480x480
                side = min(img.width, img.height)
                left = (img.width - side) // 2
                top = (img.height - side) // 2
                img = img.crop((left, top, left + side, top + side)).resize((SIZE, SIZE), Image.Resampling.LANCZOS)
                opacity = float(canvas_cfg.get("background_opacity", 0.45))
                if opacity < 0.999:
                    arr = np.asarray(img, dtype=np.float32)
                    arr[..., 3] *= opacity
                    img = Image.fromarray(np.clip(arr, 0, 255).astype(np.uint8), "RGBA")
                base.alpha_composite(img)
            except OSError:
                pass
        return base

    def _draw_bezel(self, canvas: Image.Image) -> None:
        cfg = self.layout["canvas"]
        style = cfg["bezel_style"]
        if style == "none":
            return
        color = parse_color(cfg["bezel_color"], (0x3D, 0x65, 0x4F))
        width = int(cfg["bezel_width"])
        draw = ImageDraw.Draw(canvas)

        if style == "single":
            inset = 12
            draw.ellipse((inset, inset, SIZE - inset, SIZE - inset), outline=(*color, 235), width=width)
        elif style == "double":
            inset = 12
            draw.ellipse((inset, inset, SIZE - inset, SIZE - inset), outline=(*color, 230), width=width)
            inner = inset + width + 6
            dim_color = tuple(max(0, int(c * 0.55)) for c in color)
            draw.ellipse((inner, inner, SIZE - inner, SIZE - inner), outline=(*dim_color, 180), width=1)
        elif style == "ticks":
            inset = 14
            draw.ellipse((inset, inset, SIZE - inset, SIZE - inset), outline=(*color, 150), width=max(1, width // 2))
            for deg in range(0, 360, 6):
                rad = math.radians(deg)
                major = (deg % 30 == 0)
                r_out = 224.0
                r_in = 213.0 if major else 219.0
                x0 = CENTER + r_in * math.cos(rad)
                y0 = CENTER + r_in * math.sin(rad)
                x1 = CENTER + r_out * math.cos(rad)
                y1 = CENTER + r_out * math.sin(rad)
                alpha = 235 if major else 120
                draw.line((x0, y0, x1, y1), fill=(*color, alpha), width=2 if major else 1)
        elif style == "neon":
            for extra, alpha in ((6, 40), (3, 95), (0, 240)):
                inset = 13
                draw.ellipse(
                    (inset, inset, SIZE - inset, SIZE - inset),
                    outline=(*color, alpha),
                    width=width + extra,
                )

    def _load_element_image(self, raw_path: str, width: int, height: int,
                            keep_aspect: bool, circular_mask: bool) -> Image.Image | None:
        key = (raw_path, width, height, keep_aspect, circular_mask)
        if key in self._image_cache:
            return self._image_cache[key]
        path = self._resolve_asset(raw_path)
        if path is None:
            return None
        try:
            with Image.open(path) as src:
                img = src.convert("RGBA")
        except OSError:
            return None

        w = max(8, min(480, int(width)))
        h = max(8, min(480, int(height)))
        if keep_aspect:
            scale = min(w / max(1, img.width), h / max(1, img.height))
            nw = max(1, round(img.width * scale))
            nh = max(1, round(img.height * scale))
            img = img.resize((nw, nh), Image.Resampling.LANCZOS)
        else:
            img = img.resize((w, h), Image.Resampling.LANCZOS)

        if circular_mask:
            mask = Image.new("L", img.size, 0)
            ImageDraw.Draw(mask).ellipse((0, 0, img.width - 1, img.height - 1), fill=255)
            alpha = img.getchannel("A")
            combined = Image.fromarray(np.minimum(np.asarray(alpha), np.asarray(mask)), "L")
            img.putalpha(combined)

        self._image_cache[key] = img
        return img

    @staticmethod
    def _draw_arc_with_caps(draw: ImageDraw.ImageDraw, cx: float, cy: float, radius: float,
                            thickness: int, start_deg: float, end_deg: float, color: tuple[int, int, int, int]) -> None:
        if abs(end_deg - start_deg) < 0.5:
            return
        box = (cx - radius, cy - radius, cx + radius, cy + radius)
        draw.arc(box, start=start_deg, end=end_deg, fill=color, width=thickness)
        cap_r = max(1.0, thickness / 2.0 - 0.5)
        mid_r = radius - thickness / 2.0
        for deg in (start_deg, end_deg):
            rad = math.radians(deg)
            px = cx + mid_r * math.cos(rad)
            py = cy + mid_r * math.sin(rad)
            draw.ellipse((px - cap_r, py - cap_r, px + cap_r, py + cap_r), fill=color)

    def render(self, metrics: SystemMetrics, history: dict[str, list[float]] | None = None,
               now: datetime | None = None) -> Image.Image:
        now = now or datetime.now()
        history = history or {}
        content = Image.new("RGBA", (SIZE, SIZE), (0, 0, 0, 0))
        draw = ImageDraw.Draw(content)

        for elem in self.layout["elements"]:
            if not elem.get("visible", True):
                continue
            etype = elem["type"]
            x = int(elem.get("x", 240))
            y = int(elem.get("y", 240))
            opacity = float(elem.get("opacity", 1.0))

            if etype == "shape":
                self._render_shape(draw, elem, x, y, opacity)
            elif etype == "image":
                self._render_image(content, elem, x, y, opacity)
                draw = ImageDraw.Draw(content)
            elif etype == "text":
                self._render_text(draw, elem, x, y, opacity)
            elif etype == "metric":
                self._render_metric(draw, elem, x, y, opacity, metrics, now)
            elif etype == "bar":
                self._render_bar(draw, elem, x, y, opacity, metrics, now)
            elif etype == "arc":
                self._render_arc(draw, elem, x, y, opacity, metrics, now)
            elif etype == "sparkline":
                self._render_sparkline(draw, elem, x, y, opacity, metrics, history)
            elif etype == "clock":
                self._render_clock(draw, elem, x, y, opacity, now)

        out = self._base_rgba.copy()
        if self.layout["canvas"].get("clip_circle", True):
            clipped = Image.new("RGBA", (SIZE, SIZE), (0, 0, 0, 0))
            clipped.paste(content, (0, 0), self._clip_mask)
            out.alpha_composite(clipped)
        else:
            out.alpha_composite(content)

        self._draw_bezel(out)
        return out.convert("RGB")

    def frame_key(self, metrics: SystemMetrics, now: datetime | None = None) -> tuple:
        now = now or datetime.now()
        parts: list[Any] = [self.layout["id"]]
        for elem in self.layout["elements"]:
            if not elem.get("visible", True):
                continue
            etype = elem["type"]
            if etype in ("metric", "bar", "arc", "sparkline"):
                src = str(elem.get("source") or "")
                _, text = resolve_metric_value(src, metrics, now)
                parts.append((elem["id"], text))
            elif etype == "clock":
                fmt = "%H:%M:%S" if elem.get("show_seconds") else "%H:%M"
                parts.append((elem["id"], now.strftime(fmt)))
        return tuple(parts)

    def _render_shape(self, draw: ImageDraw.ImageDraw, elem: dict[str, Any], x: int, y: int, opacity: float) -> None:
        shape = str(elem.get("shape") or "rect")
        w = max(2, int(elem.get("width", 120)))
        h = max(2, int(elem.get("height", 60)))
        fill = parse_rgba(elem.get("fill_color"), opacity, (22, 35, 48)) if elem.get("fill_color") else None
        border = parse_rgba(elem.get("border_color"), opacity, (60, 90, 115)) if elem.get("border_color") else None
        bw = max(0, int(elem.get("border_width", 1)))

        if shape == "line":
            draw.rounded_rectangle((x - w // 2, y - h // 2, x + w // 2, y + max(1, h // 2)),
                                   radius=max(1, h // 2), fill=fill or parse_rgba("#3D654F", opacity))
        elif shape == "circle":
            r = max(4, int(elem.get("radius", w // 2)))
            draw.ellipse((x - r, y - r, x + r, y + r), fill=fill, outline=border if bw > 0 else None, width=bw)
        else:
            radius = max(0, int(elem.get("radius", 12)))
            draw.rounded_rectangle(
                (x - w // 2, y - h // 2, x + w // 2, y + h // 2),
                radius=radius,
                fill=fill,
                outline=border if bw > 0 else None,
                width=bw,
            )

    def _render_image(self, canvas: Image.Image, elem: dict[str, Any], x: int, y: int, opacity: float) -> None:
        raw_path = elem.get("path")
        if not raw_path:
            return
        img = self._load_element_image(
            str(raw_path),
            int(elem.get("width", 160)),
            int(elem.get("height", 160)),
            bool(elem.get("keep_aspect", True)),
            bool(elem.get("circular_mask", False)),
        )
        if img is None:
            return
        if opacity < 0.999:
            arr = np.asarray(img, dtype=np.float32)
            arr[..., 3] *= opacity
            img = Image.fromarray(np.clip(arr, 0, 255).astype(np.uint8), "RGBA")
        canvas.alpha_composite(img, (x - img.width // 2, y - img.height // 2))

    def _render_text(self, draw: ImageDraw.ImageDraw, elem: dict[str, Any], x: int, y: int, opacity: float) -> None:
        text = str(elem.get("text") or "")
        if not text:
            return
        font_size = max(10, min(120, int(elem.get("font_size", 20))))
        font_style = str(elem.get("font_style") or "mono_bold")
        font = load_font(font_size, font_style)
        color_rgb = parse_color(elem.get("color"), (240, 246, 252))
        fill = (*color_rgb, int(round(opacity * 255)))
        align = str(elem.get("align") or "center")
        anchor = "lm" if align == "left" else "rm" if align == "right" else "mm"

        if elem.get("bg_pill"):
            bbox = draw.textbbox((x, y), text, font=font, anchor=anchor)
            pad_x = max(10, font_size // 2)
            pad_y = max(5, font_size // 4)
            pill_box = (bbox[0] - pad_x, bbox[1] - pad_y, bbox[2] + pad_x, bbox[3] + pad_y)
            pill_r = max(6, (pill_box[3] - pill_box[1]) // 2)
            bg_fill = parse_rgba(elem.get("pill_bg") or "#162330", opacity * 0.92)
            border = (*color_rgb, int(round(opacity * 150)))
            draw.rounded_rectangle(pill_box, radius=pill_r, fill=bg_fill, outline=border, width=1)

        draw.text((x, y), text, font=font, fill=fill, anchor=anchor)

    def _render_metric(self, draw: ImageDraw.ImageDraw, elem: dict[str, Any], x: int, y: int,
                       opacity: float, metrics: SystemMetrics, now: datetime) -> None:
        source = str(elem.get("source") or "cpu_temp")
        numeric, value_text = resolve_metric_value(source, metrics, now)
        meta = METRIC_SOURCE_MAP.get(source, {})
        prefix = str(elem.get("prefix") or "")
        show_unit = bool(elem.get("show_unit", True))
        unit = str(elem.get("unit_override") or meta.get("unit", "")) if show_unit else ""

        font_size = max(10, min(120, int(elem.get("font_size", 44))))
        unit_size = max(8, min(80, int(elem.get("unit_size", max(12, int(font_size * 0.48))))))
        font_style = str(elem.get("font_style") or "mono_bold")
        base_color = parse_color(elem.get("color"), (240, 246, 252))
        accent_base = parse_color(elem.get("accent_color") or elem.get("color"), (0x9E, 0xCE, 0x6A))
        accent = dynamic_metric_color(source, numeric, accent_base) if elem.get("dynamic_color") else accent_base
        alpha = int(round(opacity * 255))

        val_font = load_font(font_size, font_style)
        unit_font = load_font(unit_size, font_style)
        main_text = f"{prefix}{value_text}"

        if not unit:
            align = str(elem.get("align") or "center")
            anchor = "lm" if align == "left" else "rm" if align == "right" else "mm"
            draw.text((x, y), main_text, font=val_font, fill=(*base_color, alpha), anchor=anchor)
            return

        vb = draw.textbbox((0, 0), main_text, font=val_font, anchor="ls")
        ub = draw.textbbox((0, 0), unit, font=unit_font, anchor="ls")
        vw = vb[2] - vb[0]
        uw = ub[2] - ub[0]
        gap = max(2, font_size // 16)
        total_w = vw + gap + uw
        vh = vb[3] - vb[1]
        baseline_y = y + vh * 0.36

        align = str(elem.get("align") or "center")
        if align == "left":
            start_x = float(x)
        elif align == "right":
            start_x = float(x - total_w)
        else:
            start_x = float(x - total_w / 2.0)

        draw.text((start_x - vb[0], baseline_y), main_text, font=val_font, fill=(*base_color, alpha), anchor="ls")
        draw.text((start_x + vw + gap - ub[0], baseline_y), unit, font=unit_font, fill=(*accent, alpha), anchor="ls")

    def _render_bar(self, draw: ImageDraw.ImageDraw, elem: dict[str, Any], x: int, y: int,
                    opacity: float, metrics: SystemMetrics, now: datetime) -> None:
        source = str(elem.get("source") or "cpu_load")
        meta = METRIC_SOURCE_MAP.get(source, {})
        numeric, _ = resolve_metric_value(source, metrics, now)
        lo = float(elem.get("min_val", meta.get("min", 0)))
        hi = float(elem.get("max_val", meta.get("max", 100)))
        w = max(20, min(420, int(elem.get("width", 200))))
        h = max(4, min(48, int(elem.get("height", 10))))
        radius = min(h // 2, int(elem.get("radius", h // 2)))

        base_color = parse_color(elem.get("color"), (0x9E, 0xCE, 0x6A))
        fill_rgb = dynamic_metric_color(source, numeric, base_color) if elem.get("dynamic_color") else base_color
        track = parse_rgba(elem.get("track_color") or "#1B2A39", opacity)
        fill = (*fill_rgb, int(round(opacity * 255)))

        x0, y0 = x - w // 2, y - h // 2
        draw.rounded_rectangle((x0, y0, x0 + w, y0 + h), radius=radius, fill=track)
        if numeric is not None and hi > lo:
            frac = max(0.0, min(1.0, (numeric - lo) / (hi - lo)))
            if frac > 0.0:
                fw = max(h, round(w * frac))
                draw.rounded_rectangle((x0, y0, x0 + fw, y0 + h), radius=radius, fill=fill)

    def _render_arc(self, draw: ImageDraw.ImageDraw, elem: dict[str, Any], x: int, y: int,
                    opacity: float, metrics: SystemMetrics, now: datetime) -> None:
        source = str(elem.get("source") or "cpu_load")
        meta = METRIC_SOURCE_MAP.get(source, {})
        numeric, value_text = resolve_metric_value(source, metrics, now)
        lo = float(elem.get("min_val", meta.get("min", 0)))
        hi = float(elem.get("max_val", meta.get("max", 100)))
        radius = max(24, min(225, int(elem.get("radius", 90))))
        thickness = max(3, min(40, int(elem.get("thickness", 14))))
        start_angle = float(elem.get("start_angle", 135))
        sweep_angle = max(10.0, min(360.0, float(elem.get("sweep_angle", 270))))

        base_color = parse_color(elem.get("color"), (0x7D, 0xCF, 0xFF))
        fill_rgb = dynamic_metric_color(source, numeric, base_color) if elem.get("dynamic_color") else base_color
        track = parse_rgba(elem.get("track_color") or "#1B2A39", opacity)
        fill = (*fill_rgb, int(round(opacity * 255)))

        self._draw_arc_with_caps(draw, x, y, radius, thickness, start_angle, start_angle + sweep_angle, track)
        if numeric is not None and hi > lo:
            frac = max(0.0, min(1.0, (numeric - lo) / (hi - lo)))
            if frac > 0.0:
                self._draw_arc_with_caps(
                    draw, x, y, radius, thickness, start_angle, start_angle + sweep_angle * frac, fill
                )

        if elem.get("show_value"):
            fsize = max(12, int(elem.get("font_size", 28)))
            font = load_font(fsize, "mono_bold")
            unit = meta.get("unit", "")
            draw.text((x, y), f"{value_text}{unit}", font=font, fill=(240, 246, 252, int(round(opacity * 255))), anchor="mm")

    def _render_sparkline(self, draw: ImageDraw.ImageDraw, elem: dict[str, Any], x: int, y: int,
                          opacity: float, metrics: SystemMetrics, history: dict[str, list[float]]) -> None:
        source = str(elem.get("source") or "cpu_load")
        w = max(40, min(400, int(elem.get("width", 240))))
        h = max(24, min(200, int(elem.get("height", 80))))
        x0, y0 = x - w // 2, y - h // 2
        x1, y1 = x0 + w, y0 + h

        bg = parse_rgba(elem.get("bg_color") or "#101923", opacity * 0.92)
        border = parse_rgba(elem.get("border_color") or "#26445A", opacity)
        line_c = parse_rgba(elem.get("line_color") or "#9ECE6A", opacity)
        fill_c = parse_rgba(elem.get("fill_color") or "#244329", opacity * 0.65)
        draw.rounded_rectangle((x0, y0, x1, y1), radius=10, fill=bg, outline=border, width=1)

        # Subtle horizontal guide lines
        grid_c = parse_rgba("#223445", opacity * 0.6)
        for frac in (0.25, 0.5, 0.75):
            gy = round(y0 + h * frac)
            draw.line((x0 + 6, gy, x1 - 6, gy), fill=grid_c, width=1)

        samples = list(history.get(source) or [])
        if not samples:
            val, _ = resolve_metric_value(source, metrics)
            if val is not None:
                samples = [val, val]
        if len(samples) == 1:
            samples = [samples[0], samples[0]]
        if samples:
            samples = samples[-48:]
            maximum = max(1.0, float(elem.get("max_val", 100)))
            pad = 6
            inner_w = max(2, w - pad * 2)
            inner_h = max(2, h - pad * 2)
            pts = [
                (
                    x0 + pad + round(i * inner_w / max(1, len(samples) - 1)),
                    y1 - pad - round(inner_h * max(0.0, min(maximum, s)) / maximum),
                )
                for i, s in enumerate(samples)
            ]
            draw.polygon([(pts[0][0], y1 - pad), *pts, (pts[-1][0], y1 - pad)], fill=fill_c)
            draw.line(pts, fill=line_c, width=2)

    def _render_clock(self, draw: ImageDraw.ImageDraw, elem: dict[str, Any], x: int, y: int,
                      opacity: float, now: datetime) -> None:
        style = str(elem.get("style") or "digital")
        color = parse_rgba(elem.get("color") or "#F0F6FC", opacity)
        accent = parse_rgba(elem.get("accent_color") or "#7DCFFF", opacity)
        if style == "digital":
            fmt = "%H:%M:%S" if elem.get("show_seconds") else "%H:%M"
            fsize = max(14, min(96, int(elem.get("font_size", 36))))
            draw.text((x, y), now.strftime(fmt), font=load_font(fsize, "mono_bold"), fill=color, anchor="mm")
            return

        r = max(24, min(180, int(elem.get("radius", 68))))
        draw.ellipse((x - r, y - r, x + r, y + r), outline=accent, width=2)
        for tick in range(12):
            ang = math.radians(tick * 30 - 90)
            draw.line(
                (x + (r - 9) * math.cos(ang), y + (r - 9) * math.sin(ang),
                 x + (r - 2) * math.cos(ang), y + (r - 2) * math.sin(ang)),
                fill=color,
                width=2 if tick % 3 == 0 else 1,
            )
        h_ang = math.radians(((now.hour % 12) + now.minute / 60.0) * 30.0 - 90.0)
        m_ang = math.radians((now.minute + now.second / 60.0) * 6.0 - 90.0)
        draw.line((x, y, x + r * 0.52 * math.cos(h_ang), y + r * 0.52 * math.sin(h_ang)), fill=color, width=4)
        draw.line((x, y, x + r * 0.76 * math.cos(m_ang), y + r * 0.76 * math.sin(m_ang)), fill=accent, width=3)
        if elem.get("show_seconds", True):
            s_ang = math.radians(now.second * 6.0 - 90.0)
            draw.line((x, y, x + r * 0.84 * math.cos(s_ang), y + r * 0.84 * math.sin(s_ang)),
                      fill=(*COLOR_HOT, int(round(opacity * 255))), width=2)
        draw.ellipse((x - 4, y - 4, x + 4, y + 4), fill=accent)
