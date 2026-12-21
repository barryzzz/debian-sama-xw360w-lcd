"""Read-only discovery/preview, bounded protocol probe, and foreground display."""

import argparse
import json
import logging
import signal
import time
from pathlib import Path

from PIL import Image

from . import animation, app
from .dashboard import SLIDES, LogoDashboard
from .discovery import DeviceUnavailable, inspect, inspect_wake
from .metrics import SystemMetrics, cpu_percent, cpu_times, gpu_metrics, tctl_celsius
from .official import catalogue, render as official_render, sample_values
from .render import frame
from .transport import DEFAULT_BRIGHTNESS, ORIENTATIONS, ScreenSession, probe

PROJECT_ROOT = Path(__file__).resolve().parents[2]


def _settings():
    config = PROJECT_ROOT / "config.json"
    try:
        return json.loads(config.read_text())
    except FileNotFoundError:
        return {}


def _resolve_path(value) -> Path | None:
    if not value:
        return None
    path = Path(value)
    return path if path.is_absolute() else PROJECT_ROOT / path


def _orientation(name):
    if not name:
        return None
    try:
        return ORIENTATIONS[name]
    except KeyError:
        raise ValueError(f"未知方向：{name}") from None


def _install_sigterm_handler():
    def _handle_sigterm(_signum, _frame):
        raise KeyboardInterrupt

    signal.signal(signal.SIGTERM, _handle_sigterm)


def _sample_preview_metrics(args) -> SystemMetrics:
    cpu_load = args.cpu_load
    if cpu_load is None:
        first = cpu_times()
        if first is not None:
            time.sleep(0.15)
            cpu_load = cpu_percent(first, cpu_times())
    cpu_temp = args.cpu_temp if args.cpu_temp is not None else tctl_celsius()
    gpu = gpu_metrics()
    gpu_load = args.gpu_load if args.gpu_load is not None else gpu.utilization
    gpu_temp = args.gpu_temp if args.gpu_temp is not None else gpu.temp_c
    return SystemMetrics(
        cpu_temp=cpu_temp,
        cpu_load=cpu_load,
        gpu_temp=gpu_temp,
        gpu_load=gpu_load,
        gpu_name=gpu.name,
    )


def main():
    parser = argparse.ArgumentParser(prog="sama-lcd")
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("detect", help="只读核对 USB 身份、权限及 CPU/GPU 传感器")

    preview = commands.add_parser("preview", help="离线生成 PNG，无设备写入")
    preview.add_argument("--output", type=Path, default=Path("preview.png"))
    preview.add_argument("--background", type=Path)
    preview.add_argument("--theme", help="预览本地已导入的官方主题 ID")
    preview.add_argument("--logo", type=Path, help="预览带 Logo 轮播布局")
    preview.add_argument("--no-logo", action="store_true", help="忽略配置中的 logo，预览简洁画面")
    preview.add_argument("--slide", choices=(*SLIDES, "all"), default="cpu", help="预览轮播页（cpu/gpu/temp/all）")
    preview.add_argument("--sheen", type=float, default=None, help="预览扫光位置（0.0-1.0）")
    preview.add_argument("--cpu-load", type=float, default=None, help="离线覆盖 CPU 使用率（%%）")
    preview.add_argument("--gpu-load", type=float, default=None, help="离线覆盖 GPU 利用率（%%）")
    preview.add_argument("--cpu-temp", type=float, default=None, help="离线覆盖 CPU 温度（°C）")
    preview.add_argument("--gpu-temp", type=float, default=None, help="离线覆盖 GPU 温度（°C）")

    commands.add_parser("themes", help="列出本地已导入的官方主题")
    commands.add_parser("probe", help="向已核实设备发送一次 rev C HELLO")

    show_once = commands.add_parser("show-once", help="在 480×480 候选屏上显示单帧 TEST")
    show_once.add_argument("--orientation", choices=sorted(ORIENTATIONS), help="屏幕安装方向")
    show_once.add_argument("--brightness", type=int, help=f"屏幕背光亮度 0-100，默认 {DEFAULT_BRIGHTNESS}")

    show_image = commands.add_parser("show-image", help="在已核实屏幕显示一张图片")
    show_image.add_argument("path", type=Path, help="Pillow 可读图片，缩放到 480×480")
    show_image.add_argument("--orientation", choices=sorted(ORIENTATIONS), help="屏幕安装方向")
    show_image.add_argument("--brightness", type=int, help=f"屏幕背光亮度 0-100，默认 {DEFAULT_BRIGHTNESS}")

    animate = commands.add_parser("animate", help="循环刷新图片，产生 About 风格斜向高光")
    animate.add_argument("path", type=Path, help="Pillow 可读图片，缩放到 480×480")
    animate.add_argument("--orientation", choices=sorted(ORIENTATIONS), help="屏幕安装方向")
    animate.add_argument("--brightness", type=int, help=f"屏幕背光亮度 0-100，默认 {DEFAULT_BRIGHTNESS}")
    animate.add_argument("--fps", type=float, default=2.8, help="目标刷新率，默认 2.8")
    animate.add_argument("--sweep", type=float, default=1.4, help="扫光时长（秒），默认 1.4")
    animate.add_argument("--rest", type=float, default=0.3, help="扫光间隔（秒），默认 0.3")

    monitor = commands.add_parser("run", help="前台实时更新屏幕（支持 Logo + CPU/GPU/温度轮播）")
    monitor.add_argument("--background", type=Path)
    monitor.add_argument("--theme", help="运行指定官方主题 ID")
    monitor.add_argument("--logo", type=Path, help="使用指定 Logo 渲染轮播仪表盘")
    monitor.add_argument("--no-logo", action="store_true", help="禁用 Logo 仪表盘，回退到简洁或主题模式")
    monitor.add_argument("--orientation", choices=sorted(ORIENTATIONS), help="屏幕安装方向")
    monitor.add_argument("--brightness", type=int, help=f"屏幕背光亮度 0-100，默认 {DEFAULT_BRIGHTNESS}")
    monitor.add_argument("--slide-seconds", type=float, help="每页轮播停留时长（秒），默认 4.0")
    monitor.add_argument("--transition-seconds", type=float, help="切页过渡动画时长（秒），默认 0.45")
    monitor.add_argument("--no-sheen", action="store_true", help="关闭 Logo 斜向扫光动画")
    monitor.add_argument("--fps", type=float, help="局部刷新动画目标帧率，默认 18.0")
    monitor.add_argument("--sweep", type=float, help="扫光时长（秒），默认 1.0")
    monitor.add_argument("--rest", type=float, help="保留参数（兼容旧配置）")

    args = parser.parse_args()
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    logging.getLogger().setLevel(logging.INFO)  # Upstream configured handlers at import time.
    _install_sigterm_handler()

    try:
        if args.command == "detect":
            wake = inspect_wake()
            try:
                device = inspect()
                print(f"link={device.link} target={device.target} usb={device.usb_path}")
                print(f"readable={device.readable} writable={device.writable}")
            except DeviceUnavailable as exc:
                print(f"display=sleeping ({exc})")
            if wake is not None:
                print(f"wake_link={wake.link} target={wake.target} readable={wake.readable} writable={wake.writable}")
            gpu = gpu_metrics()
            settings = _settings()
            logo_path = _resolve_path(settings.get("logo"))
            print(f"CPU_temp={tctl_celsius()}°C cpu_stat_available={cpu_times() is not None}")
            print(f"GPU={gpu.name} temp={gpu.temp_c}°C util={gpu.utilization}%")
            print(f"orientation={settings.get('orientation', 'landscape')} logo={logo_path} (exists={bool(logo_path and logo_path.exists())})")
        elif args.command == "preview":
            settings = _settings()
            logo_path = None if args.no_logo or args.theme or args.background else (
                args.logo or _resolve_path(settings.get("logo"))
            )
            if args.theme:
                image = official_render(args.theme, sample_values(args.theme, tctl_celsius(), None))
                image.save(args.output)
                print(args.output)
            elif logo_path is not None:
                dashboard = LogoDashboard(logo_path)
                metrics = _sample_preview_metrics(args)
                if args.slide == "all":
                    outputs = []
                    for slide in SLIDES:
                        target = args.output.with_name(f"{args.output.stem}-{slide}{args.output.suffix or '.png'}")
                        dashboard.render(metrics, slide=slide, sheen_progress=args.sheen).save(target)
                        outputs.append(str(target))
                    print("\n".join(outputs))
                else:
                    dashboard.render(metrics, slide=args.slide, sheen_progress=args.sheen).save(args.output)
                    print(args.output)
            else:
                image = frame(tctl_celsius(), None, args.background)
                image.save(args.output)
                print(args.output)
        elif args.command == "themes":
            for theme in catalogue():
                print(f"{theme['id']}  {theme['name']}")
        elif args.command == "probe":
            response, rom = probe()
            print(f"rev C HELLO: {response!r}; ROM={rom}; resolution unverified")
        elif args.command == "show-once":
            settings = _settings()
            orientation = _orientation(args.orientation or settings.get("orientation", "landscape"))
            brightness = args.brightness if args.brightness is not None else settings.get("brightness", DEFAULT_BRIGHTNESS)
            with ScreenSession(orientation, brightness=brightness) as screen:
                print(f"rev C HELLO: {screen.response!r}")
                screen.show(frame(None, None, trial=True))
            print("单帧已发送；需目视确认方向、裁切、色彩")
        elif args.command == "show-image":
            settings = _settings()
            orientation = _orientation(args.orientation or settings.get("orientation", "landscape"))
            brightness = args.brightness if args.brightness is not None else settings.get("brightness", DEFAULT_BRIGHTNESS)
            with Image.open(args.path) as source:
                picture = source.convert("RGB")
            if picture.size != (480, 480):
                picture = picture.resize((480, 480), Image.Resampling.LANCZOS)
            with ScreenSession(orientation, brightness=brightness) as screen:
                print(f"rev C HELLO: {screen.response!r}")
                screen.show(picture)
            print("图片已发送；需目视确认方向、裁切、色彩")
        elif args.command == "animate":
            settings = _settings()
            orientation = _orientation(args.orientation or settings.get("orientation", "landscape"))
            brightness = args.brightness if args.brightness is not None else settings.get("brightness", DEFAULT_BRIGHTNESS)
            animation.run(args.path, orientation, args.fps, args.sweep, args.rest, brightness=brightness)
        elif args.command == "run":
            settings = _settings()
            theme_id = args.theme or settings.get("theme")
            background = args.background or _resolve_path(settings.get("background"))
            logo = None if args.no_logo or theme_id else (args.logo or _resolve_path(settings.get("logo")))
            orientation = _orientation(args.orientation or settings.get("orientation", "landscape"))
            brightness = args.brightness if args.brightness is not None else settings.get("brightness", DEFAULT_BRIGHTNESS)
            slide_seconds = args.slide_seconds if args.slide_seconds is not None else float(settings.get("slide_seconds", 4.0))
            transition_seconds = (
                args.transition_seconds if args.transition_seconds is not None
                else float(settings.get("transition_seconds", 0.45))
            )
            sheen = False if args.no_sheen else bool(settings.get("sheen", True))
            fps = args.fps if args.fps is not None else float(settings.get("fps", 18.0))
            sweep = args.sweep if args.sweep is not None else float(settings.get("sweep", 1.0))
            rest = args.rest if args.rest is not None else settings.get("rest")
            app.run(
                background=background,
                theme_id=theme_id,
                orientation=orientation,
                logo=logo,
                slide_seconds=slide_seconds,
                sheen=sheen,
                fps=fps,
                sweep=sweep,
                rest=rest,
                transition_seconds=transition_seconds,
                brightness=brightness,
            )
    except KeyboardInterrupt:
        print("已停止")
    except (OSError, ValueError, RuntimeError) as exc:
        parser.exit(1, f"错误：{exc}\n")


if __name__ == "__main__":
    main()

