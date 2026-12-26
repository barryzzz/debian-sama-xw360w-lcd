"""Read-only discovery/preview, bounded protocol probe, foreground display, web manager & tray."""

import argparse
import logging
import os
import signal
import subprocess
import time
from pathlib import Path

from PIL import Image

from . import animation, app
from .config import CONFIG_PATH, PROJECT_ROOT, VALID_STYLES, load_config, resolve_project_path
from .dashboard import SLIDES, LogoDashboard
from .discovery import DeviceUnavailable, inspect, inspect_wake
from .diy import list_layouts
from .metrics import (
    SystemMetrics,
    cpu_clock_mhz,
    cpu_opt_rpm,
    cpu_percent,
    cpu_times,
    disk_usage_percent,
    gpu_metrics,
    memory_metrics,
    tctl_celsius,
)
from .official import catalogue, render as official_render, sample_values
from .render import frame
from .styles import PRESETS, build_style_renderer
from .transport import DEFAULT_BRIGHTNESS, ORIENTATIONS, ScreenSession, probe


def _settings():
    return load_config(CONFIG_PATH)


def _resolve_path(value) -> Path | None:
    return resolve_project_path(value, PROJECT_ROOT)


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
    ram_pct, ram_used, ram_total = memory_metrics()
    return SystemMetrics(
        cpu_temp=cpu_temp,
        cpu_load=cpu_load,
        gpu_temp=gpu_temp,
        gpu_load=gpu_load,
        gpu_name=gpu.name,
        ram_percent=ram_pct,
        ram_used_gb=ram_used,
        ram_total_gb=ram_total,
        gpu_power_w=gpu.power_w,
        gpu_clock_mhz=gpu.clock_mhz,
        gpu_mem_percent=gpu.memory_percent,
        cpu_clock_mhz=cpu_clock_mhz(),
        pump_rpm=cpu_opt_rpm(),
        disk_percent=disk_usage_percent(),
    )


def main():
    parser = argparse.ArgumentParser(prog="sama-lcd")
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("detect", help="只读核对 USB 身份、权限及 CPU/GPU 传感器")
    commands.add_parser("styles", help="列出预置样式与已保存的自定义 DIY 布局")

    preview = commands.add_parser("preview", help="离线生成 PNG，无设备写入")
    preview.add_argument("--output", type=Path, default=Path("preview.png"))
    preview.add_argument("--style", choices=VALID_STYLES, help="预览指定样式（预置3种/custom/official/simple）")
    preview.add_argument("--custom-layout", help="当 --style custom 时指定 DIY 布局 ID")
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

    monitor = commands.add_parser("run", help="前台实时更新屏幕（支持 3 种预设样式、自定义 DIY 与热重载）")
    monitor.add_argument("--style", choices=VALID_STYLES, help="覆盖当前显示样式")
    monitor.add_argument("--custom-layout", help="使用指定的自定义 DIY 布局 ID")
    monitor.add_argument("--background", type=Path)
    monitor.add_argument("--theme", help="运行指定官方主题 ID")
    monitor.add_argument("--logo", type=Path, help="使用指定 Logo 渲染轮播仪表盘")
    monitor.add_argument("--no-logo", action="store_true", help="禁用 Logo 仪表盘，回退到简洁或主题模式")
    monitor.add_argument("--orientation", choices=sorted(ORIENTATIONS), help="屏幕安装方向")
    monitor.add_argument("--brightness", type=int, help=f"屏幕背光亮度 0-100，默认 {DEFAULT_BRIGHTNESS}")
    monitor.add_argument("--sample-interval", type=float, help="传感器采样刷新间隔（秒），默认 1.0")
    monitor.add_argument("--slide-seconds", type=float, help="每页轮播停留时长（秒），默认 4.0")
    monitor.add_argument("--transition-seconds", type=float, help="切页过渡动画时长（秒），默认 0.45")
    monitor.add_argument("--no-sheen", action="store_true", help="关闭 Logo 斜向扫光动画")
    monitor.add_argument("--fps", type=float, help="局部刷新动画目标帧率，默认 18.0")
    monitor.add_argument("--sweep", type=float, help="扫光时长（秒），默认 1.0")
    monitor.add_argument("--rest", type=float, help="保留参数（兼容旧配置）")
    monitor.add_argument("--no-hot-reload", action="store_true", help="关闭 config.json 实时热重载")

    web = commands.add_parser("web", help="启动本地 Web 管理后台与 DIY 编辑器服务")
    web.add_argument("--host", help="监听地址，默认 127.0.0.1")
    web.add_argument("--port", type=int, help="监听端口，默认 18360")
    web.add_argument("--open", action="store_true", help="启动后自动打开管理页面")

    tray = commands.add_parser("tray", help="启动系统托盘显示服务（点击托盘进入管理页面）")
    tray.add_argument("--host", help="管理页面监听地址，默认 127.0.0.1")
    tray.add_argument("--port", type=int, help="管理页面监听端口，默认 18360")

    args = parser.parse_args()
    settings = _settings()
    level = getattr(logging, str(settings.get("log_level", "INFO")).upper(), logging.INFO)
    logging.basicConfig(level=level, format="%(asctime)s %(levelname)s %(message)s")
    logging.getLogger().setLevel(level)  # Upstream configured handlers at import time.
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
            logo_path = _resolve_path(settings.get("logo"))
            ram_pct, ram_used, ram_total = memory_metrics()
            print(f"CPU_temp={tctl_celsius()}°C cpu_stat_available={cpu_times() is not None}")
            print(f"GPU={gpu.name} temp={gpu.temp_c}°C util={gpu.utilization}%")
            if ram_pct is not None:
                print(f"RAM={ram_pct:.1f}% ({ram_used:.1f}/{ram_total:.1f} GiB)")
            print(
                f"style={settings.get('style')} orientation={settings.get('orientation', 'portrait')} "
                f"logo={logo_path} (exists={bool(logo_path and logo_path.exists())})"
            )
        elif args.command == "styles":
            print("=== 预置默认样式 (3) ===")
            for preset in PRESETS:
                mark = "*" if settings.get("style") == preset["id"] else " "
                print(f"{mark} {preset['id']:18s}  {preset['name']} — {preset['description']}")
            layouts = list_layouts()
            print("\n=== 自定义 DIY 布局 ===")
            if not layouts:
                print("  (暂无已保存的 DIY 布局，请在管理页面中创建)")
            for item in layouts:
                mark = "*" if (settings.get("style") == "custom" and settings.get("custom_layout") == item["id"]) else " "
                print(f"{mark} {item['id']:18s}  {item['name']} ({len(item['elements'])} 个元素)")
        elif args.command == "preview":
            style = args.style
            if style is None:
                if args.theme:
                    style = "official"
                elif args.no_logo or args.background:
                    style = "simple"
                elif args.logo:
                    style = "logo_carousel"
                else:
                    style = settings.get("style", "logo_carousel")

            if style == "official" and (args.theme or settings.get("theme")):
                tid = args.theme or settings.get("theme")
                image = official_render(tid, sample_values(tid, tctl_celsius(), None))
                image.save(args.output)
                print(args.output)
            elif style == "logo_carousel":
                logo_path = args.logo or _resolve_path(settings.get("logo"))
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
            elif style in ("dual_arc_cockpit", "cyber_hud_grid", "custom"):
                metrics = _sample_preview_metrics(args)
                renderer = build_style_renderer(
                    style,
                    logo_path=args.logo or _resolve_path(settings.get("logo")),
                    custom_layout_id=args.custom_layout or settings.get("custom_layout"),
                )
                sample_history = {
                    "cpu_load": [18, 22, 26, 35, 31, 44, 52, 41, 38, 29, metrics.cpu_load or 32],
                    "gpu_load": [10, 14, 20, 38, 46, 58, 62, 54, 48, 42, metrics.gpu_load or 45],
                    "cpu_temp": [40, 42, 43, 45, 44, 47, 49, 46, 45, 43, metrics.cpu_temp or 44],
                    "gpu_temp": [34, 35, 36, 39, 41, 43, 44, 42, 40, 38, metrics.gpu_temp or 39],
                    "ram_percent": [42, 43, 43, 44, 45, 46, 45, 45, 44, 44, metrics.ram_percent or 44],
                }
                renderer.render(metrics, history=sample_history).save(args.output)
                print(args.output)
            else:
                image = frame(tctl_celsius(), None, args.background or _resolve_path(settings.get("background")))
                image.save(args.output)
                print(args.output)
        elif args.command == "themes":
            for theme in catalogue():
                print(f"{theme['id']}  {theme['name']}")
        elif args.command == "probe":
            response, rom = probe()
            print(f"rev C HELLO: {response!r}; ROM={rom}; resolution unverified")
        elif args.command == "show-once":
            orientation = _orientation(args.orientation or settings.get("orientation", "landscape"))
            brightness = args.brightness if args.brightness is not None else settings.get("brightness", DEFAULT_BRIGHTNESS)
            with ScreenSession(orientation, brightness=brightness) as screen:
                print(f"rev C HELLO: {screen.response!r}")
                screen.show(frame(None, None, trial=True))
            print("单帧已发送；需目视确认方向、裁切、色彩")
        elif args.command == "show-image":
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
            orientation = _orientation(args.orientation or settings.get("orientation", "landscape"))
            brightness = args.brightness if args.brightness is not None else settings.get("brightness", DEFAULT_BRIGHTNESS)
            animation.run(args.path, orientation, args.fps, args.sweep, args.rest, brightness=brightness)
        elif args.command == "run":
            style = args.style
            if style is None:
                if args.theme:
                    style = "official"
                elif args.no_logo:
                    style = "simple"
                else:
                    style = settings.get("style", "logo_carousel")

            theme_id = args.theme or settings.get("theme")
            background = args.background or _resolve_path(settings.get("background"))
            logo = None if args.no_logo else (args.logo or _resolve_path(settings.get("logo")))
            custom_layout = args.custom_layout or settings.get("custom_layout")
            orientation = _orientation(args.orientation or settings.get("orientation", "landscape"))
            brightness = args.brightness if args.brightness is not None else settings.get("brightness", DEFAULT_BRIGHTNESS)
            sample_interval = (
                args.sample_interval if args.sample_interval is not None
                else float(settings.get("sample_interval", 1.0))
            )
            slide_seconds = args.slide_seconds if args.slide_seconds is not None else float(settings.get("slide_seconds", 4.0))
            transition_seconds = (
                args.transition_seconds if args.transition_seconds is not None
                else float(settings.get("transition_seconds", 0.45))
            )
            sheen = False if args.no_sheen else bool(settings.get("sheen", True))
            fps = args.fps if args.fps is not None else float(settings.get("fps", 18.0))
            sweep = args.sweep if args.sweep is not None else float(settings.get("sweep", 1.0))
            rest = args.rest if args.rest is not None else settings.get("rest")
            wake_on_resume = bool(settings.get("wake_on_resume", True))
            startup_delay = float(settings.get("startup_delay", 0.0))

            cli_overrides = {
                "style": args.style,
                "custom_layout": args.custom_layout,
                "theme": args.theme,
                "background": args.background,
                "logo": args.logo,
                "orientation": args.orientation,
                "brightness": args.brightness,
                "sample_interval": args.sample_interval,
                "slide_seconds": args.slide_seconds,
                "transition_seconds": args.transition_seconds,
                "fps": args.fps,
                "sweep": args.sweep,
            }
            if args.no_sheen:
                cli_overrides["sheen"] = False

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
                style=style,
                custom_layout=custom_layout,
                sample_interval=sample_interval,
                wake_on_resume=wake_on_resume,
                startup_delay=startup_delay,
                watch_config=None if args.no_hot_reload else CONFIG_PATH,
                cli_overrides=cli_overrides,
            )
        elif args.command == "web":
            from .web_server import serve

            host = args.host or settings.get("manager_host", "127.0.0.1")
            port = args.port or int(settings.get("manager_port", 18360))
            serve(host=host, port=port, open_browser=args.open)
        elif args.command == "tray":
            tray_script = PROJECT_ROOT / "tray.sh"
            cmd = [str(tray_script)]
            if args.host:
                cmd.extend(["--host", args.host])
            if args.port:
                cmd.extend(["--port", str(args.port)])
            os.execv(cmd[0], cmd)
    except KeyboardInterrupt:
        print("已停止")
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as exc:
        parser.exit(1, f"错误：{exc}\n")


if __name__ == "__main__":
    main()
