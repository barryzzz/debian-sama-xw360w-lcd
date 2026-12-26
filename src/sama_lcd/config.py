"""Persistent configuration schema, atomic read/write, and user data paths."""

from __future__ import annotations

import json
import os
import tempfile
from pathlib import Path
from typing import Any

PROJECT_ROOT = Path(__file__).resolve().parents[2]
CONFIG_PATH = PROJECT_ROOT / "config.json"
USER_DATA_DIR = PROJECT_ROOT / "user_data"
LAYOUTS_DIR = USER_DATA_DIR / "layouts"
UPLOADS_DIR = USER_DATA_DIR / "uploads"

VALID_STYLES = (
    "logo_carousel",
    "dual_arc_cockpit",
    "cyber_hud_grid",
    "custom",
    "official",
    "simple",
)

VALID_ORIENTATIONS = (
    "portrait",
    "landscape",
    "reverse-portrait",
    "reverse-landscape",
)

VALID_LOG_LEVELS = ("DEBUG", "INFO", "WARNING", "ERROR")

DEFAULT_CONFIG: dict[str, Any] = {
    "style": "logo_carousel",
    "custom_layout": None,
    "logo": "assets/about-logo.png",
    "background": None,
    "theme": None,
    "orientation": "portrait",
    "brightness": 85,
    "sample_interval": 1.0,
    "slide_seconds": 4.0,
    "transition_seconds": 0.45,
    "sheen": True,
    "fps": 18.0,
    "sweep": 1.0,
    "wake_on_resume": True,
    "startup_delay": 0.0,
    "log_level": "INFO",
    "manager_host": "127.0.0.1",
    "manager_port": 18360,
    "auto_apply": True,
}


def resolve_project_path(value: str | Path | None, root: Path = PROJECT_ROOT) -> Path | None:
    if not value:
        return None
    path = Path(value)
    return path if path.is_absolute() else (root / path)


def relative_to_project(path: Path, root: Path = PROJECT_ROOT) -> str:
    try:
        return str(path.resolve().relative_to(root.resolve()))
    except ValueError:
        return str(path)


def _clamp_float(value: Any, default: float, lo: float, hi: float) -> float:
    try:
        num = float(value)
    except (TypeError, ValueError):
        return default
    return max(lo, min(hi, num))


def _clamp_int(value: Any, default: int, lo: int, hi: int) -> int:
    try:
        num = int(round(float(value)))
    except (TypeError, ValueError):
        return default
    return max(lo, min(hi, num))


def normalize_config(raw: dict[str, Any] | None) -> dict[str, Any]:
    """Return a clean, validated configuration dictionary with safe defaults."""
    data = dict(raw or {})
    merged = dict(DEFAULT_CONFIG)
    merged.update(data)

    # Infer legacy style when migrating an older config.json that had no explicit "style".
    if "style" not in data or data.get("style") not in VALID_STYLES:
        if merged.get("theme"):
            merged["style"] = "official"
        elif merged.get("logo"):
            merged["style"] = "logo_carousel"
        else:
            merged["style"] = "simple"

    orientation = str(merged.get("orientation") or "portrait")
    merged["orientation"] = orientation if orientation in VALID_ORIENTATIONS else "portrait"

    merged["brightness"] = _clamp_int(merged.get("brightness"), 85, 0, 100)
    merged["sample_interval"] = round(_clamp_float(merged.get("sample_interval"), 1.0, 0.25, 10.0), 2)
    merged["slide_seconds"] = round(_clamp_float(merged.get("slide_seconds"), 4.0, 1.0, 60.0), 2)
    merged["transition_seconds"] = round(_clamp_float(merged.get("transition_seconds"), 0.45, 0.0, 2.0), 2)
    merged["sheen"] = bool(merged.get("sheen", True))
    merged["fps"] = round(_clamp_float(merged.get("fps"), 18.0, 1.0, 24.0), 1)
    merged["sweep"] = round(_clamp_float(merged.get("sweep"), 1.0, 0.0, 5.0), 2)
    merged["wake_on_resume"] = bool(merged.get("wake_on_resume", True))
    merged["startup_delay"] = round(_clamp_float(merged.get("startup_delay"), 0.0, 0.0, 60.0), 1)

    log_level = str(merged.get("log_level") or "INFO").upper()
    merged["log_level"] = log_level if log_level in VALID_LOG_LEVELS else "INFO"

    merged["manager_host"] = str(merged.get("manager_host") or "127.0.0.1")
    merged["manager_port"] = _clamp_int(merged.get("manager_port"), 18360, 1024, 65535)
    merged["auto_apply"] = bool(merged.get("auto_apply", True))

    for nullable_key in ("custom_layout", "logo", "background", "theme"):
        val = merged.get(nullable_key)
        merged[nullable_key] = str(val) if val else None

    return merged


def load_config(path: Path = CONFIG_PATH) -> dict[str, Any]:
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
        if not isinstance(raw, dict):
            raw = {}
    except (FileNotFoundError, OSError, ValueError):
        raw = {}
    return normalize_config(raw)


def save_config(updates: dict[str, Any], path: Path = CONFIG_PATH, replace: bool = False) -> dict[str, Any]:
    """Atomically write updated configuration to disk and return normalized config."""
    current = {} if replace else load_config(path)
    current.update(updates)
    normalized = normalize_config(current)
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(
        "w",
        encoding="utf-8",
        dir=path.parent,
        prefix=".config-",
        suffix=".json",
        delete=False,
    ) as stream:
        tmp_path = Path(stream.name)
        json.dump(normalized, stream, ensure_ascii=False, indent=2)
        stream.write("\n")
    os.replace(tmp_path, path)
    return normalized


def file_mtime(path: Path | None) -> float | None:
    if path is None:
        return None
    try:
        return path.stat().st_mtime
    except OSError:
        return None
