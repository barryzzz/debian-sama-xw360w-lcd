"""Foreground monitoring loop supporting 3 preset styles, DIY layouts, official themes, and hot-reload."""

from __future__ import annotations

from collections import deque
from dataclasses import dataclass
from datetime import datetime
import logging
from pathlib import Path
import time
from typing import Any

import serial

from .config import (
    CONFIG_PATH,
    LAYOUTS_DIR,
    PROJECT_ROOT,
    file_mtime,
    load_config,
    resolve_project_path,
)
from .dashboard import SLIDES, LogoDashboard
from .discovery import DeviceMismatch, DeviceUnavailable
from .diy import layout_file_path
from .metrics import CpuPackagePower, MetricsSampler, cpu_percent, cpu_times, tctl_celsius
from .official import render as official_render, sample_values
from .render import frame
from .styles import build_style_renderer
from .transport import DEFAULT_BRIGHTNESS, ORIENTATIONS, NoHelloResponse, ProtocolMismatch, ScreenSession

LOG = logging.getLogger(__name__)
HELLO_ATTEMPTS = 10
MIN_PARTIAL_PERIOD = 0.04


def _fmt(value: float | None, precision: int = 1) -> str:
    return "--" if value is None else f"{value:.{precision}f}"


def _sleep_gap_seconds() -> float:
    """Difference between CLOCK_BOOTTIME and CLOCK_MONOTONIC; grows across system suspend."""
    if hasattr(time, "CLOCK_BOOTTIME"):
        try:
            return time.clock_gettime(time.CLOCK_BOOTTIME) - time.monotonic()
        except OSError:
            pass
    return 0.0


def _pace(frame_started: float, min_period: float) -> None:
    remaining = min_period - (time.monotonic() - frame_started)
    if remaining > 0:
        time.sleep(remaining)


class _ConfigReload(Exception):
    """Internal signal raised when config.json or active DIY layout changes on disk."""


@dataclass
class _RuntimeSpec:
    style: str
    custom_layout: str | None
    logo: Path | None
    background: Path | None
    theme_id: str | None
    orientation: Any
    brightness: int
    sample_interval: float
    slide_seconds: float
    transition_seconds: float
    sheen: bool
    fps: float
    sweep: float
    wake_on_resume: bool


class _ConfigWatcher:
    """Monitors config.json and active custom layout file for live hot-reload."""

    def __init__(self, config_path: Path | None, custom_layout_id: str | None = None):
        self.config_path = config_path
        self._layout_path = (
            layout_file_path(custom_layout_id, LAYOUTS_DIR) if custom_layout_id else None
        )
        self._config_mtime = file_mtime(self.config_path)
        self._layout_mtime = file_mtime(self._layout_path)
        self._last_check = 0.0

    def set_custom_layout(self, custom_layout_id: str | None) -> None:
        self._layout_path = (
            layout_file_path(custom_layout_id, LAYOUTS_DIR) if custom_layout_id else None
        )
        self._layout_mtime = file_mtime(self._layout_path)

    def sync(self) -> None:
        self._config_mtime = file_mtime(self.config_path)
        self._layout_mtime = file_mtime(self._layout_path)

    def has_changed(self, now: float | None = None) -> bool:
        if self.config_path is None:
            return False
        now = time.monotonic() if now is None else now
        if now - self._last_check < 0.35:
            return False
        self._last_check = now
        cfg_m = file_mtime(self.config_path)
        lay_m = file_mtime(self._layout_path)
        return cfg_m != self._config_mtime or lay_m != self._layout_mtime


def _animate_transition(
    screen: ScreenSession,
    dashboard: LogoDashboard,
    metrics,
    from_slide: str,
    to_slide: str,
    duration: float,
    min_period: float,
) -> None:
    if duration > 0.0:
        started = time.monotonic()
        while True:
            frame_started = time.monotonic()
            progress = (frame_started - started) / duration
            if progress >= 1.0:
                break
            panel, x, y = dashboard.render_transition_region(metrics, from_slide, to_slide, progress)
            screen.show_region(panel, x, y)
            _pace(frame_started, min_period)
    settled, x, y = dashboard.render_panel_region(metrics, to_slide)
    screen.show_region(settled, x, y)


def _animate_logo_sheen(
    screen: ScreenSession,
    dashboard: LogoDashboard,
    duration: float,
    min_period: float,
) -> None:
    if duration <= 0.0:
        return
    started = time.monotonic()
    while True:
        frame_started = time.monotonic()
        progress = (frame_started - started) / duration
        if progress >= 1.0:
            break
        logo, x, y = dashboard.render_logo_region(progress)
        screen.show_region(logo, x, y)
        _pace(frame_started, min_period)
    clean_logo, x, y = dashboard.render_logo_region(None)
    screen.show_region(clean_logo, x, y)


def _run_logo_dashboard(
    screen: ScreenSession,
    dashboard: LogoDashboard,
    sampler: MetricsSampler,
    slide_seconds: float,
    sheen: bool,
    fps: float,
    sweep: float,
    transition_seconds: float = 0.45,
    wake_on_resume: bool = True,
    watcher: _ConfigWatcher | None = None,
) -> None:
    slide_duration = max(1.0, float(slide_seconds))
    min_period = max(MIN_PARTIAL_PERIOD, 1.0 / max(1.0, float(fps)))
    sweep_sec = max(0.0, float(sweep)) if sheen else 0.0
    trans_sec = max(0.0, float(transition_seconds))

    current_index = 0
    current_slide = SLIDES[current_index]
    metrics = sampler.sample(time.monotonic(), force=True)
    screen.show(dashboard.render(metrics, current_slide, sheen_progress=None))

    slide_started = time.monotonic()
    last_log = slide_started
    last_sleep_gap = _sleep_gap_seconds()
    last_panel_key = dashboard.panel_key(metrics, current_slide)
    sheen_pending = sheen and sweep_sec > 0.0

    LOG.info(
        "style=logo_carousel slide=%s CPU=%s%% (%s°C) GPU=%s%% (%s°C)",
        current_slide,
        _fmt(metrics.cpu_load),
        _fmt(metrics.cpu_temp),
        _fmt(metrics.gpu_load),
        _fmt(metrics.gpu_temp),
    )

    while True:
        now = time.monotonic()
        if watcher is not None and watcher.has_changed(now):
            raise _ConfigReload

        current_sleep_gap = _sleep_gap_seconds()
        if wake_on_resume and (current_sleep_gap - last_sleep_gap > 5.0):
            LOG.info("检测到系统从休眠恢复，重新点亮屏幕并同步画面")
            last_sleep_gap = current_sleep_gap
            screen.wake_display()
            metrics = sampler.sample(now, force=True)
            screen.show(dashboard.render(metrics, current_slide, sheen_progress=None))
            slide_started = time.monotonic()
            last_panel_key = dashboard.panel_key(metrics, current_slide)
            sheen_pending = sheen and sweep_sec > 0.0
            continue
        last_sleep_gap = current_sleep_gap

        elapsed_in_slide = now - slide_started

        if elapsed_in_slide >= slide_duration:
            next_index = (current_index + 1) % len(SLIDES)
            next_slide = SLIDES[next_index]
            metrics = sampler.sample(now)
            _animate_transition(screen, dashboard, metrics, current_slide, next_slide, trans_sec, min_period)
            current_index = next_index
            current_slide = next_slide
            slide_started = time.monotonic()
            last_panel_key = dashboard.panel_key(metrics, current_slide)
            sheen_pending = sheen and sweep_sec > 0.0
            if slide_started - last_log >= 30.0:
                LOG.info(
                    "slide=%s CPU=%s%% (%s°C) GPU=%s%% (%s°C)",
                    current_slide,
                    _fmt(metrics.cpu_load),
                    _fmt(metrics.cpu_temp),
                    _fmt(metrics.gpu_load),
                    _fmt(metrics.gpu_temp),
                )
                last_log = slide_started
            continue

        if sheen_pending and elapsed_in_slide >= 0.12:
            _animate_logo_sheen(screen, dashboard, sweep_sec, min_period)
            sheen_pending = False
            continue

        metrics = sampler.sample(now)
        key = dashboard.panel_key(metrics, current_slide)
        if key != last_panel_key:
            panel, x, y = dashboard.render_panel_region(metrics, current_slide)
            screen.show_region(panel, x, y)
            last_panel_key = key

        remaining = slide_duration - (time.monotonic() - slide_started)
        if remaining > 0:
            time.sleep(min(0.15, remaining))


def _run_full_frame_style(
    screen: ScreenSession,
    renderer,
    sampler: MetricsSampler,
    style_name: str,
    sample_interval: float,
    wake_on_resume: bool = True,
    watcher: _ConfigWatcher | None = None,
) -> None:
    interval = max(0.25, float(sample_interval))
    sampler.set_interval(interval)
    last_sleep_gap = _sleep_gap_seconds()
    last_key = None
    last_log = 0.0

    while True:
        now_mono = time.monotonic()
        if watcher is not None and watcher.has_changed(now_mono):
            raise _ConfigReload

        current_sleep_gap = _sleep_gap_seconds()
        if wake_on_resume and (current_sleep_gap - last_sleep_gap > 5.0):
            LOG.info("检测到系统从休眠恢复，重新点亮屏幕并同步画面")
            last_sleep_gap = current_sleep_gap
            screen.wake_display()
            last_key = None
            continue
        last_sleep_gap = current_sleep_gap

        metrics = sampler.sample(now_mono, force=(last_key is None))
        wall_now = datetime.now()
        key = renderer.frame_key(metrics, wall_now)
        if key != last_key:
            img = renderer.render(metrics, history=sampler.history, now=wall_now)
            screen.show(img)
            last_key = key
            if now_mono - last_log >= 30.0:
                LOG.info(
                    "style=%s CPU=%s%% (%s°C) GPU=%s%% (%s°C) RAM=%s%%",
                    style_name,
                    _fmt(metrics.cpu_load),
                    _fmt(metrics.cpu_temp),
                    _fmt(metrics.gpu_load),
                    _fmt(metrics.gpu_temp),
                    _fmt(metrics.ram_percent),
                )
                last_log = now_mono

        time.sleep(min(0.25, interval))


def _spec_from_config(config: dict[str, Any], overrides: dict[str, Any] | None = None) -> _RuntimeSpec:
    cfg = dict(config)
    for k, v in (overrides or {}).items():
        if v is not None:
            cfg[k] = v

    orient_val = cfg.get("orientation")
    if isinstance(orient_val, str):
        orientation = ORIENTATIONS.get(orient_val, ORIENTATIONS["portrait"])
    else:
        orientation = orient_val

    logo_val = cfg.get("logo")
    logo = logo_val if isinstance(logo_val, Path) else resolve_project_path(logo_val, PROJECT_ROOT)
    bg_val = cfg.get("background")
    background = bg_val if isinstance(bg_val, Path) else resolve_project_path(bg_val, PROJECT_ROOT)

    return _RuntimeSpec(
        style=str(cfg.get("style") or "logo_carousel"),
        custom_layout=cfg.get("custom_layout"),
        logo=logo,
        background=background,
        theme_id=cfg.get("theme"),
        orientation=orientation,
        brightness=int(cfg.get("brightness", DEFAULT_BRIGHTNESS)),
        sample_interval=float(cfg.get("sample_interval", 1.0)),
        slide_seconds=float(cfg.get("slide_seconds", 4.0)),
        transition_seconds=float(cfg.get("transition_seconds", 0.45)),
        sheen=bool(cfg.get("sheen", True)),
        fps=float(cfg.get("fps", 18.0)),
        sweep=float(cfg.get("sweep", 1.0)),
        wake_on_resume=bool(cfg.get("wake_on_resume", True)),
    )


def _apply_screen_settings(screen: ScreenSession, spec: _RuntimeSpec) -> None:
    changed = False
    clamped = max(0, min(100, int(spec.brightness)))
    if screen.brightness != clamped:
        screen.brightness = clamped
        changed = True
    if spec.orientation is not None and screen.orientation != spec.orientation:
        screen.orientation = spec.orientation
        changed = True
    if changed:
        screen.wake_display()


def run(
    background: Path | None = None,
    theme_id: str | None = None,
    orientation=None,
    logo: Path | None = None,
    slide_seconds: float = 4.0,
    sheen: bool = True,
    fps: float = 18.0,
    sweep: float = 1.0,
    rest: float | None = None,
    transition_seconds: float = 0.45,
    brightness: int | None = None,
    style: str | None = None,
    custom_layout: str | None = None,
    sample_interval: float = 1.0,
    wake_on_resume: bool = True,
    startup_delay: float = 0.0,
    watch_config: Path | None = None,
    cli_overrides: dict[str, Any] | None = None,
):
    del rest  # Retained for backwards-compatible signature.
    if startup_delay > 0:
        LOG.info("按启动配置等待 %.1f 秒后初始化屏幕…", startup_delay)
        time.sleep(startup_delay)

    resolved_style = style
    if resolved_style is None:
        if theme_id:
            resolved_style = "official"
        elif logo is not None:
            resolved_style = "logo_carousel"
        else:
            resolved_style = "simple"

    spec = _RuntimeSpec(
        style=resolved_style,
        custom_layout=custom_layout,
        logo=logo,
        background=background,
        theme_id=theme_id,
        orientation=orientation,
        brightness=DEFAULT_BRIGHTNESS if brightness is None else brightness,
        sample_interval=sample_interval,
        slide_seconds=slide_seconds,
        transition_seconds=transition_seconds,
        sheen=sheen,
        fps=fps,
        sweep=sweep,
        wake_on_resume=wake_on_resume,
    )

    watcher = _ConfigWatcher(watch_config, spec.custom_layout) if watch_config is not None else None
    sampler = MetricsSampler(interval=spec.sample_interval)
    sampler.prime()
    power_sampler = CpuPackagePower()
    cpu_history = deque(maxlen=64)
    previous = cpu_times()
    last_log = 0.0
    unanswered_hello = 0

    while True:
        try:
            session_ctx = (
                ScreenSession(spec.orientation)
                if (brightness is None and watch_config is None)
                else ScreenSession(spec.orientation, brightness=spec.brightness)
            )
            with session_ctx as screen:
                unanswered_hello = 0
                LOG.info("屏幕已连接：%s（当前样式：%s）", screen.response, spec.style)

                while True:
                    try:
                        if spec.style == "logo_carousel" and spec.logo is not None:
                            dashboard = LogoDashboard(spec.logo)
                            sampler.set_interval(spec.sample_interval)
                            _run_logo_dashboard(
                                screen,
                                dashboard,
                                sampler,
                                slide_seconds=spec.slide_seconds,
                                sheen=spec.sheen,
                                fps=spec.fps,
                                sweep=spec.sweep,
                                transition_seconds=spec.transition_seconds,
                                wake_on_resume=spec.wake_on_resume,
                                watcher=watcher,
                            )
                        elif spec.style in ("dual_arc_cockpit", "cyber_hud_grid", "custom"):
                            renderer = build_style_renderer(
                                spec.style,
                                logo_path=spec.logo,
                                custom_layout_id=spec.custom_layout,
                            )
                            _run_full_frame_style(
                                screen,
                                renderer,
                                sampler,
                                style_name=spec.style,
                                sample_interval=spec.sample_interval,
                                wake_on_resume=spec.wake_on_resume,
                                watcher=watcher,
                            )
                        else:
                            # Legacy official theme or simple fallback mode
                            interval = max(0.25, float(spec.sample_interval))
                            while True:
                                started = time.monotonic()
                                if watcher is not None and watcher.has_changed(started):
                                    raise _ConfigReload
                                current = cpu_times()
                                load = cpu_percent(previous, current)
                                previous = current
                                if load is not None:
                                    cpu_history.append(load)
                                temp = tctl_celsius()
                                values = (
                                    sample_values(spec.theme_id, temp, load, power_sampler)
                                    if (spec.style == "official" and spec.theme_id)
                                    else None
                                )
                                if started - last_log >= 10:
                                    power = values.get("CPUPWR") if values else None
                                    power_note = (
                                        f" CPU package={power:.1f}W"
                                        if power is not None
                                        else " CPU package=--W"
                                        if values and "CPUPWR" in values
                                        else ""
                                    )
                                    LOG.info("Tctl=%s°C CPU=%s%%%s", _fmt(temp), _fmt(load), power_note)
                                    last_log = started
                                if spec.style == "official" and spec.theme_id:
                                    screen.show(
                                        official_render(spec.theme_id, values, history={"CPULOAD": cpu_history})
                                    )
                                else:
                                    screen.show(frame(temp, load, spec.background))
                                time.sleep(max(0.05, interval - (time.monotonic() - started)))
                    except _ConfigReload:
                        if watch_config is None:
                            continue
                        new_cfg = load_config(watch_config)
                        spec = _spec_from_config(new_cfg, cli_overrides)
                        logging.getLogger().setLevel(getattr(logging, new_cfg.get("log_level", "INFO"), logging.INFO))
                        if watcher is not None:
                            watcher.set_custom_layout(spec.custom_layout)
                            watcher.sync()
                        _apply_screen_settings(screen, spec)
                        LOG.info(
                            "检测到配置更新，已热重载：style=%s brightness=%d sample_interval=%.2fs fps=%.1f",
                            spec.style,
                            spec.brightness,
                            spec.sample_interval,
                            spec.fps,
                        )
        except NoHelloResponse as exc:
            unanswered_hello += 1
            if unanswered_hello >= HELLO_ATTEMPTS:
                raise ProtocolMismatch(f"屏幕连续 {HELLO_ATTEMPTS} 次未应答 HELLO") from exc
            LOG.warning("%s；2 秒后重试（%d/%d）", exc, unanswered_hello, HELLO_ATTEMPTS)
        except DeviceUnavailable as exc:
            LOG.warning("等待原屏幕设备恢复：%s", exc)
        except (DeviceMismatch, ProtocolMismatch, PermissionError):
            raise
        except (serial.SerialException, OSError) as exc:
            LOG.warning("串口暂时失联，2 秒后重新核对原设备：%s", exc)
        time.sleep(2)
