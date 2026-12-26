"""Local HTTP management server & REST API for SAMA XW360W LCD control and DIY studio."""

from __future__ import annotations

import base64
from dataclasses import asdict
from datetime import datetime
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import logging
import mimetypes
from pathlib import Path
import re
import shutil
import subprocess
import threading
import time
from typing import Any
from urllib.parse import parse_qs, urlparse

from PIL import Image

from .config import (
    CONFIG_PATH,
    LAYOUTS_DIR,
    PROJECT_ROOT,
    UPLOADS_DIR,
    VALID_ORIENTATIONS,
    VALID_STYLES,
    load_config,
    relative_to_project,
    resolve_project_path,
    save_config,
)
from .dashboard import SLIDES, LogoDashboard
from .diy import (
    METRIC_SOURCES,
    CustomLayoutRenderer,
    delete_layout,
    list_assets,
    list_layouts,
    load_layout,
    make_template_layout,
    normalize_layout,
    save_layout,
)
from .metrics import MetricsSampler, SystemMetrics
from .official import catalogue as official_catalogue
from .service_ctl import (
    ALLOWED_SERVICES,
    LCD_SERVICE,
    control_service,
    get_service_status,
    inspect_hardware,
    install_user_services,
    read_service_logs,
)
from .styles import PRESETS, build_style_renderer

LOG = logging.getLogger(__name__)
WEB_UI_DIR = Path(__file__).resolve().parent / "web_ui"
MAX_UPLOAD_BYTES = 8 * 1024 * 1024


class LiveMetricsBroker:
    """Thread-safe background metrics sampler for instant UI telemetry and sparkline previews."""

    def __init__(self, interval: float = 1.0):
        self._sampler = MetricsSampler(interval=interval)
        self._sampler.prime()
        self._lock = threading.Lock()
        self._stop = threading.Event()
        self._metrics = SystemMetrics()
        self._history: dict[str, list[float]] = {}
        self._thread: threading.Thread | None = None

    def start(self) -> None:
        if self._thread is not None and self._thread.is_alive():
            return
        self._stop.clear()
        self._thread = threading.Thread(target=self._loop, name="sama-metrics", daemon=True)
        self._thread.start()

    def stop(self) -> None:
        self._stop.set()
        if self._thread is not None:
            self._thread.join(timeout=2.0)

    def _loop(self) -> None:
        # Tiny initial wait so the very first cpu_percent reading is valid.
        time.sleep(0.12)
        while not self._stop.is_set():
            try:
                m = self._sampler.sample(force=True)
                hist = self._sampler.history
                with self._lock:
                    self._metrics = m
                    self._history = hist
            except Exception:
                LOG.debug("metrics poll failed", exc_info=True)
            self._stop.wait(1.0)

    def snapshot(self) -> tuple[SystemMetrics, dict[str, list[float]]]:
        with self._lock:
            m = self._metrics
            h = {k: list(v) for k, v in self._history.items()}
        if m.cpu_temp is None and m.cpu_load is None and m.ram_percent is None:
            m = self._sampler.sample(force=True)
            h = self._sampler.history
        return m, h


def _override_metrics(base: SystemMetrics, overrides: dict[str, Any] | None) -> SystemMetrics:
    if not overrides:
        return base
    data = asdict(base)
    for field in (
        "cpu_load", "cpu_temp", "gpu_load", "gpu_temp",
        "ram_percent", "ram_used_gb", "ram_total_gb",
        "cpu_power_w", "gpu_power_w", "gpu_clock_mhz",
        "gpu_mem_percent", "cpu_clock_mhz", "disk_percent",
    ):
        val = overrides.get(field)
        if val is not None and val != "":
            try:
                data[field] = float(val)
            except (TypeError, ValueError):
                pass
    if overrides.get("pump_rpm") not in (None, ""):
        try:
            data["pump_rpm"] = int(float(overrides["pump_rpm"]))
        except (TypeError, ValueError):
            pass
    return SystemMetrics(**data)


def _sample_history_with_fallback(history: dict[str, list[float]], metrics: SystemMetrics, simulated: bool) -> dict[str, list[float]]:
    if not simulated and any(len(v) >= 4 for v in history.values()):
        return history
    cpu = metrics.cpu_load if metrics.cpu_load is not None else 34.0
    gpu = metrics.gpu_load if metrics.gpu_load is not None else 48.0
    ct = metrics.cpu_temp if metrics.cpu_temp is not None else 46.0
    gt = metrics.gpu_temp if metrics.gpu_temp is not None else 41.0
    ram = metrics.ram_percent if metrics.ram_percent is not None else 44.0
    wave = (-14, -9, -4, 3, -2, 8, 12, 6, 1, -5, 4, 9, 3, 0)
    return {
        "cpu_load": [max(2.0, min(100.0, cpu + d)) for d in wave],
        "gpu_load": [max(2.0, min(100.0, gpu + d * 0.9)) for d in reversed(wave)],
        "cpu_temp": [max(25.0, min(95.0, ct + d * 0.35)) for d in wave],
        "gpu_temp": [max(25.0, min(95.0, gt + d * 0.35)) for d in wave],
        "ram_percent": [max(5.0, min(100.0, ram + d * 0.2)) for d in wave],
    }


def _pil_to_png_bytes(image: Image.Image) -> bytes:
    buf = io.BytesIO()
    image.save(buf, format="PNG", optimize=False)
    return buf.getvalue()


def _sanitize_upload_name(raw_name: str) -> str:
    stem = re.sub(r"[^a-zA-Z0-9_-]+", "-", Path(raw_name or "image").stem).strip("-_")[:40] or "img"
    suffix = Path(raw_name or "image.png").suffix.lower()
    if suffix not in (".png", ".jpg", ".jpeg", ".webp"):
        suffix = ".png"
    return f"{stem}-{int(time.time())}{suffix}"


class ManagerServer(ThreadingHTTPServer):
    allow_reuse_address = True

    def __init__(
        self,
        server_address: tuple[str, int],
        *,
        config_path: Path = CONFIG_PATH,
        layouts_dir: Path = LAYOUTS_DIR,
        uploads_dir: Path = UPLOADS_DIR,
        project_root: Path = PROJECT_ROOT,
        broker: LiveMetricsBroker | None = None,
    ):
        self.config_path = config_path
        self.layouts_dir = layouts_dir
        self.uploads_dir = uploads_dir
        self.project_root = project_root
        self.broker = broker or LiveMetricsBroker()
        self.broker.start()
        super().__init__(server_address, ManagerRequestHandler)

    def server_close(self) -> None:
        self.broker.stop()
        super().server_close()


class ManagerRequestHandler(BaseHTTPRequestHandler):
    server: ManagerServer

    def log_message(self, format: str, *args: Any) -> None:
        LOG.debug("HTTP %s - " + format, self.address_string(), *args)

    def _send_json(self, payload: Any, status: int = HTTPStatus.OK) -> None:
        body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def _send_bytes(self, data: bytes, content_type: str, status: int = HTTPStatus.OK, cache: str = "no-store") -> None:
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", cache)
        self.end_headers()
        self.wfile.write(data)

    def _read_json_body(self) -> dict[str, Any]:
        length = int(self.headers.get("Content-Length") or "0")
        if length <= 0:
            return {}
        if length > MAX_UPLOAD_BYTES * 2:
            raise ValueError("请求体过大")
        raw = self.rfile.read(length)
        parsed = json.loads(raw.decode("utf-8"))
        if not isinstance(parsed, dict):
            raise ValueError("请求体必须是 JSON 对象")
        return parsed

    def _serve_static(self, rel_path: str) -> None:
        clean = rel_path.lstrip("/") or "index.html"
        target = (WEB_UI_DIR / clean).resolve()
        if not str(target).startswith(str(WEB_UI_DIR.resolve())) or not target.is_file():
            self._send_json({"error": "Not found"}, HTTPStatus.NOT_FOUND)
            return
        ctype, _ = mimetypes.guess_type(str(target))
        self._send_bytes(target.read_bytes(), ctype or "application/octet-stream", cache="no-cache")

    def _serve_asset(self, rel_path: str) -> None:
        target = resolve_project_path(rel_path, self.server.project_root)
        allowed_roots = (
            (self.server.project_root / "assets").resolve(),
            self.server.uploads_dir.resolve(),
        )
        if target is None or not target.is_file():
            self._send_json({"error": "Asset not found"}, HTTPStatus.NOT_FOUND)
            return
        resolved = target.resolve()
        if not any(str(resolved).startswith(str(r)) for r in allowed_roots):
            self._send_json({"error": "Forbidden asset path"}, HTTPStatus.FORBIDDEN)
            return
        ctype, _ = mimetypes.guess_type(str(resolved))
        self._send_bytes(resolved.read_bytes(), ctype or "image/png", cache="max-age=60")

    def do_GET(self) -> None:  # noqa: N802
        parsed = urlparse(self.path)
        path = parsed.path
        qs = {k: v[-1] for k, v in parse_qs(parsed.query).items()}

        try:
            if path == "/api/health":
                cfg = load_config(self.server.config_path)
                metrics, _ = self.server.broker.snapshot()
                lcd_status = get_service_status(LCD_SERVICE)
                self._send_json({
                    "ok": True,
                    "style": cfg["style"],
                    "custom_layout": cfg["custom_layout"],
                    "lcd_service": lcd_status,
                    "metrics": asdict(metrics),
                })
                return

            if path == "/api/state":
                cfg = load_config(self.server.config_path)
                metrics, history = self.server.broker.snapshot()
                self._send_json({
                    "config": cfg,
                    "presets": PRESETS,
                    "layouts": list_layouts(self.server.layouts_dir),
                    "metric_sources": METRIC_SOURCES,
                    "assets": list_assets(self.server.project_root, self.server.uploads_dir),
                    "official_themes": official_catalogue(),
                    "valid_styles": list(VALID_STYLES),
                    "valid_orientations": list(VALID_ORIENTATIONS),
                    "services": {u: get_service_status(u) for u in ALLOWED_SERVICES},
                    "hardware": inspect_hardware(),
                    "metrics": asdict(metrics),
                    "history": history,
                })
                return

            if path == "/api/metrics":
                metrics, history = self.server.broker.snapshot()
                self._send_json({"metrics": asdict(metrics), "history": history})
                return

            if path == "/api/config":
                self._send_json({"config": load_config(self.server.config_path)})
                return

            if path == "/api/layouts":
                self._send_json({"layouts": list_layouts(self.server.layouts_dir)})
                return

            if path.startswith("/api/layouts/"):
                layout_id = path.removeprefix("/api/layouts/").strip("/")
                layout = load_layout(layout_id, self.server.layouts_dir)
                if layout is None:
                    self._send_json({"error": "未找到该 DIY 布局"}, HTTPStatus.NOT_FOUND)
                    return
                self._send_json({"layout": layout})
                return

            if path.startswith("/api/template/"):
                tpl_id = path.removeprefix("/api/template/").strip("/")
                self._send_json({"layout": make_template_layout(tpl_id)})
                return

            if path == "/api/assets":
                self._send_json({"assets": list_assets(self.server.project_root, self.server.uploads_dir)})
                return

            if path == "/api/asset-file":
                self._serve_asset(qs.get("path", ""))
                return

            if path == "/api/logs":
                unit = qs.get("unit", LCD_SERVICE)
                lines = int(qs.get("lines", "60"))
                self._send_json(read_service_logs(unit, lines))
                return

            if path == "/api/preview/current.png" or path.startswith("/api/preview/preset/"):
                cfg = load_config(self.server.config_path)
                live_metrics, live_history = self.server.broker.snapshot()
                simulated = qs.get("simulate") == "1"
                if simulated:
                    sim_defaults = {
                        "cpu_load": 42,
                        "cpu_temp": 54,
                        "gpu_load": 68,
                        "gpu_temp": 58,
                        "ram_percent": 49,
                        "ram_used_gb": 15.6,
                        "ram_total_gb": 32.0,
                        "gpu_power_w": 145,
                        "gpu_clock_mhz": 2460,
                        "cpu_power_w": 62,
                        "cpu_clock_mhz": 4800,
                        "pump_rpm": 2650,
                        "disk_percent": 52,
                    }
                    sim_defaults.update(qs)
                    metrics = _override_metrics(live_metrics, sim_defaults)
                else:
                    metrics = _override_metrics(live_metrics, qs)

                history = _sample_history_with_fallback(live_history, metrics, simulated)
                if path == "/api/preview/current.png":
                    style_id = qs.get("style") or cfg["style"]
                    custom_id = qs.get("custom_layout") or cfg.get("custom_layout")
                else:
                    style_id = path.removeprefix("/api/preview/preset/").removesuffix(".png")
                    custom_id = qs.get("custom_layout") or cfg.get("custom_layout")

                if style_id == "logo_carousel":
                    logo_path = resolve_project_path(cfg.get("logo") or "assets/about-logo.png", self.server.project_root)
                    dash = LogoDashboard(logo_path)
                    slide = qs.get("slide", "cpu")
                    if slide not in SLIDES:
                        slide = "cpu"
                    img = dash.render(metrics, slide=slide)
                elif style_id in ("dual_arc_cockpit", "cyber_hud_grid", "custom"):
                    renderer = build_style_renderer(
                        style_id,
                        logo_path=resolve_project_path(cfg.get("logo"), self.server.project_root),
                        custom_layout_id=custom_id,
                        project_root=self.server.project_root,
                        layouts_dir=self.server.layouts_dir,
                    )
                    img = renderer.render(metrics, history=history, now=datetime.now())
                else:
                    from .render import frame

                    img = frame(metrics.cpu_temp, metrics.cpu_load, resolve_project_path(cfg.get("background"), self.server.project_root))

                self._send_bytes(_pil_to_png_bytes(img), "image/png")
                return

            if path in ("/", "/index.html"):
                self._serve_static("index.html")
                return
            if path.startswith("/static/"):
                self._serve_static(path.removeprefix("/static/"))
                return

            self._send_json({"error": "Not found"}, HTTPStatus.NOT_FOUND)
        except (ValueError, FileNotFoundError) as exc:
            self._send_json({"error": str(exc)}, HTTPStatus.BAD_REQUEST)
        except Exception as exc:
            LOG.exception("GET %s failed", path)
            self._send_json({"error": f"服务器内部错误：{exc}"}, HTTPStatus.INTERNAL_SERVER_ERROR)

    def do_POST(self) -> None:  # noqa: N802
        parsed = urlparse(self.path)
        path = parsed.path

        try:
            body = self._read_json_body()

            if path == "/api/config":
                restart_service = bool(body.pop("restart_service", False))
                updated = save_config(body, self.server.config_path)
                service_result = None
                if restart_service:
                    service_result = control_service(LCD_SERVICE, "restart")
                self._send_json({"ok": True, "config": updated, "service_result": service_result})
                return

            if path == "/api/layouts":
                layout_data = body.get("layout", body)
                saved = save_layout(layout_data, self.server.layouts_dir)
                apply_now = bool(body.get("apply", False))
                cfg = None
                if apply_now:
                    cfg = save_config({"style": "custom", "custom_layout": saved["id"]}, self.server.config_path)
                self._send_json({"ok": True, "layout": saved, "config": cfg})
                return

            if path == "/api/preview/custom":
                layout_data = normalize_layout(body.get("layout", body))
                live_metrics, live_history = self.server.broker.snapshot()
                sim_overrides = body.get("metrics") if isinstance(body.get("metrics"), dict) else None
                simulated = bool(sim_overrides)
                metrics = _override_metrics(live_metrics, sim_overrides)
                history = _sample_history_with_fallback(live_history, metrics, simulated)
                renderer = CustomLayoutRenderer(layout_data, project_root=self.server.project_root)
                img = renderer.render(metrics, history=history, now=datetime.now())
                self._send_bytes(_pil_to_png_bytes(img), "image/png")
                return

            if path == "/api/assets/upload":
                filename = str(body.get("filename") or "upload.png")
                b64 = str(body.get("data_base64") or "")
                if "," in b64 and b64.startswith("data:"):
                    b64 = b64.split(",", 1)[1]
                raw = base64.b64decode(b64)
                if len(raw) > MAX_UPLOAD_BYTES:
                    raise ValueError("图片大小不能超过 8 MB")
                with Image.open(io.BytesIO(raw)) as img:
                    img.verify()
                self.server.uploads_dir.mkdir(parents=True, exist_ok=True)
                target = self.server.uploads_dir / _sanitize_upload_name(filename)
                target.write_bytes(raw)
                rel = relative_to_project(target, self.server.project_root)
                self._send_json({
                    "ok": True,
                    "asset": {"name": target.name, "path": rel, "kind": "upload"},
                    "assets": list_assets(self.server.project_root, self.server.uploads_dir),
                })
                return

            if path == "/api/service/install":
                self._send_json(install_user_services(self.server.project_root))
                return

            if path.startswith("/api/service/"):
                parts = path.removeprefix("/api/service/").strip("/").split("/")
                if len(parts) != 2:
                    self._send_json({"error": "无效的服务操作路径"}, HTTPStatus.BAD_REQUEST)
                    return
                unit, action = parts
                self._send_json(control_service(unit, action))
                return

            self._send_json({"error": "Not found"}, HTTPStatus.NOT_FOUND)
        except (ValueError, FileNotFoundError) as exc:
            self._send_json({"error": str(exc)}, HTTPStatus.BAD_REQUEST)
        except Exception as exc:
            LOG.exception("POST %s failed", path)
            self._send_json({"error": f"请求处理失败：{exc}"}, HTTPStatus.INTERNAL_SERVER_ERROR)

    def do_DELETE(self) -> None:  # noqa: N802
        parsed = urlparse(self.path)
        path = parsed.path
        try:
            if path.startswith("/api/layouts/"):
                layout_id = path.removeprefix("/api/layouts/").strip("/")
                deleted = delete_layout(layout_id, self.server.layouts_dir)
                if not deleted:
                    self._send_json({"error": "未找到该 DIY 布局"}, HTTPStatus.NOT_FOUND)
                    return
                cfg = load_config(self.server.config_path)
                if cfg.get("custom_layout") == layout_id:
                    cfg = save_config({"custom_layout": None, "style": "logo_carousel"}, self.server.config_path)
                self._send_json({"ok": True, "deleted": layout_id, "config": cfg})
                return
            self._send_json({"error": "Not found"}, HTTPStatus.NOT_FOUND)
        except Exception as exc:
            LOG.exception("DELETE %s failed", path)
            self._send_json({"error": str(exc)}, HTTPStatus.INTERNAL_SERVER_ERROR)


def open_manager_window(url: str) -> bool:
    """Open the management console as an app window (Chromium --app) or default browser."""
    for browser in ("chromium", "google-chrome", "brave"):
        exe = shutil.which(browser)
        if exe:
            try:
                subprocess.Popen(
                    [exe, f"--app={url}", "--window-size=1260,820"],
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.DEVNULL,
                    start_new_session=True,
                )
                return True
            except OSError:
                continue
    opener = shutil.which("xdg-open")
    if opener:
        try:
            subprocess.Popen(
                [opener, url],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
                start_new_session=True,
            )
            return True
        except OSError:
            pass
    return False


def serve(host: str = "127.0.0.1", port: int = 18360, open_browser: bool = False) -> None:
    server = ManagerServer((host, int(port)))
    url = f"http://{host}:{port}"
    LOG.info("SAMA XW360W 管理后台已启动：%s", url)
    if open_browser:
        open_manager_window(url)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        LOG.info("正在关闭管理后台…")
    finally:
        server.server_close()
