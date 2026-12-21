"""Foreground monitoring loop supporting official themes, logo dashboard, and simple view."""

import logging
import time
from collections import deque
from pathlib import Path
import serial

from .dashboard import SLIDES, LogoDashboard
from .discovery import DeviceMismatch, DeviceUnavailable
from .metrics import CpuPackagePower, MetricsSampler, cpu_percent, cpu_times, tctl_celsius
from .official import render as official_render, sample_values
from .render import frame
from .transport import NoHelloResponse, ProtocolMismatch, ScreenSession

LOG = logging.getLogger(__name__)
HELLO_ATTEMPTS = 10
MIN_PARTIAL_PERIOD = 0.05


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
        "slide=%s CPU=%s%% (%s°C) GPU=%s%% (%s°C)",
        current_slide,
        _fmt(metrics.cpu_load),
        _fmt(metrics.cpu_temp),
        _fmt(metrics.gpu_load),
        _fmt(metrics.gpu_temp),
    )

    while True:
        now = time.monotonic()
        current_sleep_gap = _sleep_gap_seconds()
        if current_sleep_gap - last_sleep_gap > 5.0:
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
):
    del rest  # Retained for backwards-compatible signature.
    use_dashboard = logo is not None and not theme_id
    dashboard = LogoDashboard(logo) if use_dashboard else None
    sampler = MetricsSampler(interval=1.0) if use_dashboard else None
    if sampler is not None:
        sampler.prime()

    power_sampler = CpuPackagePower()
    cpu_history = deque(maxlen=64)
    previous = None if use_dashboard else cpu_times()
    last_log = 0.0
    unanswered_hello = 0

    while True:
        try:
            session_ctx = (
                ScreenSession(orientation) if brightness is None
                else ScreenSession(orientation, brightness=brightness)
            )
            with session_ctx as screen:
                unanswered_hello = 0
                LOG.info("屏幕已连接：%s", screen.response)
                if dashboard is not None and sampler is not None:
                    _run_logo_dashboard(
                        screen,
                        dashboard,
                        sampler,
                        slide_seconds=slide_seconds,
                        sheen=sheen,
                        fps=fps,
                        sweep=sweep,
                        transition_seconds=transition_seconds,
                    )
                    continue

                while True:
                    started = time.monotonic()
                    current = cpu_times()
                    load = cpu_percent(previous, current)
                    previous = current
                    if load is not None:
                        cpu_history.append(load)
                    temp = tctl_celsius()
                    values = sample_values(theme_id, temp, load, power_sampler) if theme_id else None
                    if started - last_log >= 10:
                        power = values.get("CPUPWR") if values else None
                        power_note = (f" CPU package={power:.1f}W" if power is not None else
                                      " CPU package=--W" if values and "CPUPWR" in values else "")
                        LOG.info("Tctl=%s°C CPU=%s%%%s", _fmt(temp), _fmt(load), power_note)
                        last_log = started
                    if theme_id:
                        screen.show(official_render(theme_id, values, history={"CPULOAD": cpu_history}))
                    else:
                        screen.show(frame(temp, load, background))
                    time.sleep(max(0, 1 - (time.monotonic() - started)))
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

