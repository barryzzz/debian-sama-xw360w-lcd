"""Linux StatusNotifierItem (SNI) system tray service with DBusMenu and managed Web console.

Runs using system Python 3 + PyGObject (GLib/Gio) without requiring Pillow/numpy in system site-packages.
Left-clicking the tray icon opens the local SAMA XW360W management page.
"""

from __future__ import annotations

import argparse
import json
import logging
import math
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import threading
import time
from typing import Any
from urllib.error import URLError
from urllib.request import Request, urlopen

from .config import CONFIG_PATH, PROJECT_ROOT, load_config

LOG = logging.getLogger(__name__)

SNI_OBJECT_PATH = "/StatusNotifierItem"
MENU_OBJECT_PATH = "/MenuBar"
WATCHER_BUS = "org.kde.StatusNotifierWatcher"
WATCHER_PATH = "/StatusNotifierWatcher"
WATCHER_IFACE = "org.kde.StatusNotifierWatcher"
LCD_UNIT = "sama-xw360w-lcd.service"

SNI_INTROSPECTION_XML = """
<node>
  <interface name="org.kde.StatusNotifierItem">
    <method name="ContextMenu">
      <arg name="x" type="i" direction="in"/>
      <arg name="y" type="i" direction="in"/>
    </method>
    <method name="Activate">
      <arg name="x" type="i" direction="in"/>
      <arg name="y" type="i" direction="in"/>
    </method>
    <method name="SecondaryActivate">
      <arg name="x" type="i" direction="in"/>
      <arg name="y" type="i" direction="in"/>
    </method>
    <method name="Scroll">
      <arg name="delta" type="i" direction="in"/>
      <arg name="orientation" type="s" direction="in"/>
    </method>
    <signal name="NewTitle"/>
    <signal name="NewIcon"/>
    <signal name="NewAttentionIcon"/>
    <signal name="NewOverlayIcon"/>
    <signal name="NewToolTip"/>
    <signal name="NewStatus">
      <arg name="status" type="s"/>
    </signal>
    <property name="Category" type="s" access="read"/>
    <property name="Id" type="s" access="read"/>
    <property name="Title" type="s" access="read"/>
    <property name="Status" type="s" access="read"/>
    <property name="WindowId" type="i" access="read"/>
    <property name="IconName" type="s" access="read"/>
    <property name="IconPixmap" type="a(iiay)" access="read"/>
    <property name="OverlayIconName" type="s" access="read"/>
    <property name="OverlayIconPixmap" type="a(iiay)" access="read"/>
    <property name="AttentionIconName" type="s" access="read"/>
    <property name="AttentionIconPixmap" type="a(iiay)" access="read"/>
    <property name="AttentionMovieName" type="s" access="read"/>
    <property name="ToolTip" type="(sa(iiay)ss)" access="read"/>
    <property name="ItemIsMenu" type="b" access="read"/>
    <property name="Menu" type="o" access="read"/>
  </interface>
</node>
"""

DBUSMENU_INTROSPECTION_XML = """
<node>
  <interface name="com.canonical.dbusmenu">
    <method name="GetLayout">
      <arg name="parentId" type="i" direction="in"/>
      <arg name="recursionDepth" type="i" direction="in"/>
      <arg name="propertyNames" type="as" direction="in"/>
      <arg name="revision" type="u" direction="out"/>
      <arg name="layout" type="(ia{sv}av)" direction="out"/>
    </method>
    <method name="GetGroupProperties">
      <arg name="ids" type="ai" direction="in"/>
      <arg name="propertyNames" type="as" direction="in"/>
      <arg name="properties" type="a(ia{sv})" direction="out"/>
    </method>
    <method name="GetProperty">
      <arg name="id" type="i" direction="in"/>
      <arg name="name" type="s" direction="in"/>
      <arg name="value" type="v" direction="out"/>
    </method>
    <method name="Event">
      <arg name="id" type="i" direction="in"/>
      <arg name="eventId" type="s" direction="in"/>
      <arg name="data" type="v" direction="in"/>
      <arg name="timestamp" type="u" direction="in"/>
    </method>
    <method name="EventGroup">
      <arg name="events" type="a(isvu)" direction="in"/>
      <arg name="idErrors" type="ai" direction="out"/>
    </method>
    <method name="AboutToShow">
      <arg name="id" type="i" direction="in"/>
      <arg name="needUpdate" type="b" direction="out"/>
    </method>
    <method name="AboutToShowGroup">
      <arg name="ids" type="ai" direction="in"/>
      <arg name="updatesNeeded" type="ai" direction="out"/>
      <arg name="idErrors" type="ai" direction="out"/>
    </method>
    <signal name="ItemsPropertiesUpdated">
      <arg name="updatedProps" type="a(ia{sv})"/>
      <arg name="removedProps" type="a(ias)"/>
    </signal>
    <signal name="LayoutUpdated">
      <arg name="revision" type="u"/>
      <arg name="parent" type="i"/>
    </signal>
    <signal name="ItemActivationRequested">
      <arg name="id" type="i"/>
      <arg name="timestamp" type="u"/>
    </signal>
    <property name="Version" type="u" access="read"/>
    <property name="TextDirection" type="s" access="read"/>
    <property name="Status" type="s" access="read"/>
    <property name="IconThemePath" type="as" access="read"/>
  </interface>
</node>
"""

STATUS_COLORS = {
    "active": (0x9E, 0xCE, 0x6A),   # Emerald green
    "stopped": (0xE0, 0xAF, 0x68),  # Amber
    "failed": (0xF7, 0x76, 0x8E),   # Coral red
}


def render_tray_icon_argb(size: int, status: str = "active") -> bytes:
    """Render a crisp anti-aliased circular LCD icon in ARGB32 network byte order."""
    accent = STATUS_COLORS.get(status, STATUS_COLORS["stopped"])
    bg = (0x10, 0x1A, 0x24)
    cyan = (0x7D, 0xCF, 0xFF)
    buf = bytearray(size * size * 4)
    cx = (size - 1) / 2.0
    cy = (size - 1) / 2.0
    outer_r = size * 0.46
    ring_inner = size * 0.34
    core_arc_r = size * 0.22
    core_arc_w = max(1.5, size * 0.08)

    for y in range(size):
        dy = y - cy
        for x in range(size):
            dx = x - cx
            dist = math.hypot(dx, dy)
            idx = (y * size + x) * 4

            if dist > outer_r + 1.0:
                continue

            # Outer anti-aliased circle coverage
            cov = max(0.0, min(1.0, outer_r + 0.5 - dist))
            if cov <= 0.0:
                continue

            if dist >= ring_inner:
                r, g, b = accent
            else:
                r, g, b = bg
                # Inner stylized circular gauge arc & center pulse dot
                ang = (math.degrees(math.atan2(dy, dx)) + 360.0) % 360.0
                if abs(dist - core_arc_r) <= core_arc_w * 0.55 and (ang >= 135.0 or ang <= 45.0):
                    r, g, b = cyan
                elif dist <= size * 0.09:
                    r, g, b = accent

            a = int(round(cov * 255))
            buf[idx] = a
            buf[idx + 1] = r
            buf[idx + 2] = g
            buf[idx + 3] = b
    return bytes(buf)


def build_icon_pixmaps(status: str = "active") -> list[tuple[int, int, bytes]]:
    return [
        (32, 32, render_tray_icon_argb(32, status)),
        (64, 64, render_tray_icon_argb(64, status)),
    ]


def open_management_ui(url: str) -> bool:
    """Open the management web UI in a dedicated app window (Chromium) or default browser."""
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


class BackendClient:
    """Thin HTTP client + optional managed subprocess for sama_lcd.web_server."""

    def __init__(self, host: str, port: int, project_root: Path = PROJECT_ROOT):
        self.host = host
        self.port = int(port)
        self.base_url = f"http://{self.host}:{self.port}"
        self.project_root = project_root
        self._proc: subprocess.Popen | None = None

    def request_json(self, path: str, method: str = "GET", payload: dict[str, Any] | None = None,
                     timeout: float = 2.5) -> dict[str, Any] | None:
        url = f"{self.base_url}{path}"
        data = json.dumps(payload).encode("utf-8") if payload is not None else None
        headers = {"Content-Type": "application/json"} if data is not None else {}
        req = Request(url, data=data, headers=headers, method=method)
        try:
            with urlopen(req, timeout=timeout) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except (URLError, OSError, ValueError):
            return None

    def ensure_started(self, wait_seconds: float = 6.0) -> bool:
        if self.request_json("/api/health", timeout=0.8) is not None:
            LOG.info("已连接到运行中的管理后台：%s", self.base_url)
            return True

        run_sh = self.project_root / "run.sh"
        cmd = [str(run_sh), "web", "--host", self.host, "--port", str(self.port)]
        LOG.info("启动本地管理后台：%s", " ".join(cmd))
        self._proc = subprocess.Popen(
            cmd,
            cwd=str(self.project_root),
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            start_new_session=True,
        )
        deadline = time.monotonic() + wait_seconds
        while time.monotonic() < deadline:
            if self._proc.poll() is not None:
                LOG.error("管理后台意外退出（exit=%s）", self._proc.returncode)
                return False
            if self.request_json("/api/health", timeout=0.5) is not None:
                LOG.info("管理后台就绪：%s", self.base_url)
                return True
            time.sleep(0.2)
        return False

    def stop(self) -> None:
        if self._proc is None:
            return
        if self._proc.poll() is None:
            try:
                self._proc.terminate()
                self._proc.wait(timeout=3.0)
            except (OSError, subprocess.TimeoutExpired):
                try:
                    self._proc.kill()
                except OSError:
                    pass
        self._proc = None


class SamaTrayService:
    """StatusNotifierItem + DBusMenu implementation over Gio.DBus."""

    MENU_OPEN = 1
    MENU_STYLE_LOGO = 10
    MENU_STYLE_COCKPIT = 11
    MENU_STYLE_CYBER = 12
    MENU_STYLE_CUSTOM = 13
    MENU_SVC_START = 20
    MENU_SVC_RESTART = 21
    MENU_SVC_STOP = 22
    MENU_SVC_AUTOSTART = 23
    MENU_QUIT = 99

    def __init__(self, host: str = "127.0.0.1", port: int = 18360):
        import gi

        gi.require_version("GLib", "2.0")
        gi.require_version("Gio", "2.0")
        from gi.repository import GLib, Gio

        self.GLib = GLib
        self.Gio = Gio

        self.backend = BackendClient(host, port)
        self.loop = GLib.MainLoop()
        self.bus_name = f"org.kde.StatusNotifierItem-{os.getpid()}-1"
        self._conn = None
        self._sni_reg_id = 0
        self._menu_reg_id = 0
        self._name_owner_id = 0
        self._watcher_watch_id = 0
        self._menu_revision = 1
        self._stop_event = threading.Event()
        self._poll_thread: threading.Thread | None = None

        self._status_key = "stopped"
        self._active_style = "logo_carousel"
        self._lcd_active = False
        self._lcd_enabled = False
        self._tooltip_body = "正在连接水冷屏状态…"
        self._icon_cache = {
            k: build_icon_pixmaps(k) for k in ("active", "stopped", "failed")
        }

    def _variant_icon_pixmap(self, status_key: str):
        pixmaps = self._icon_cache.get(status_key, self._icon_cache["stopped"])
        return self.GLib.Variant("a(iiay)", pixmaps)

    def _variant_tooltip(self):
        return self.GLib.Variant(
            "(sa(iiay)ss)",
            ("", [], "SAMA XW360W 水冷屏", self._tooltip_body),
        )

    def _menu_items_spec(self) -> list[tuple[int, dict[str, Any]]]:
        style_map = [
            (self.MENU_STYLE_LOGO, "预设 1：品牌徽标轮播", "logo_carousel"),
            (self.MENU_STYLE_COCKPIT, "预设 2：双弧仪表驾驶舱", "dual_arc_cockpit"),
            (self.MENU_STYLE_CYBER, "预设 3：赛博四象限矩阵", "cyber_hud_grid"),
            (self.MENU_STYLE_CUSTOM, "自定义 DIY 样式", "custom"),
        ]
        items: list[tuple[int, dict[str, Any]]] = [
            (self.MENU_OPEN, {"label": "打开管理页面", "enabled": True, "visible": True}),
            (2, {"type": "separator", "visible": True}),
        ]
        for item_id, label, style_id in style_map:
            items.append((
                item_id,
                {
                    "label": label,
                    "toggle-type": "radio",
                    "toggle-state": 1 if self._active_style == style_id else 0,
                    "enabled": True,
                    "visible": True,
                },
            ))
        items.extend([
            (3, {"type": "separator", "visible": True}),
            (self.MENU_SVC_START, {"label": "启动水冷屏服务", "enabled": not self._lcd_active, "visible": True}),
            (self.MENU_SVC_RESTART, {"label": "重启水冷屏服务", "enabled": True, "visible": True}),
            (self.MENU_SVC_STOP, {"label": "停止水冷屏服务", "enabled": self._lcd_active, "visible": True}),
            (
                self.MENU_SVC_AUTOSTART,
                {
                    "label": "登录自动启动水冷屏",
                    "toggle-type": "checkmark",
                    "toggle-state": 1 if self._lcd_enabled else 0,
                    "enabled": True,
                    "visible": True,
                },
            ),
            (4, {"type": "separator", "visible": True}),
            (self.MENU_QUIT, {"label": "退出托盘", "enabled": True, "visible": True}),
        ])
        return items

    def _props_to_variant_dict(self, props: dict[str, Any]) -> dict[str, Any]:
        out = {}
        for k, v in props.items():
            if isinstance(v, bool):
                out[k] = self.GLib.Variant("b", v)
            elif isinstance(v, int):
                out[k] = self.GLib.Variant("i", v)
            else:
                out[k] = self.GLib.Variant("s", str(v))
        return out

    def _build_menu_layout(self):
        children = []
        for item_id, props in self._menu_items_spec():
            vprops = self._props_to_variant_dict(props)
            children.append(self.GLib.Variant("(ia{sv}av)", (item_id, vprops, [])))
        root_props = {"children-display": self.GLib.Variant("s", "submenu")}
        return (0, root_props, children)

    def _on_sni_get_property(self, _conn, _sender, _path, _iface, prop_name):
        GLib = self.GLib
        if prop_name == "Category":
            return GLib.Variant("s", "Hardware")
        if prop_name == "Id":
            return GLib.Variant("s", "sama-xw360w-lcd")
        if prop_name == "Title":
            return GLib.Variant("s", "SAMA XW360W 水冷屏")
        if prop_name == "Status":
            return GLib.Variant("s", "Active")
        if prop_name == "WindowId":
            return GLib.Variant("i", 0)
        if prop_name == "IconName":
            return GLib.Variant("s", "")
        if prop_name == "IconPixmap":
            return self._variant_icon_pixmap(self._status_key)
        if prop_name in ("OverlayIconName", "AttentionIconName", "AttentionMovieName"):
            return GLib.Variant("s", "")
        if prop_name in ("OverlayIconPixmap", "AttentionIconPixmap"):
            return GLib.Variant("a(iiay)", [])
        if prop_name == "ToolTip":
            return self._variant_tooltip()
        if prop_name == "ItemIsMenu":
            return GLib.Variant("b", False)
        if prop_name == "Menu":
            return GLib.Variant("o", MENU_OBJECT_PATH)
        return None

    def _on_sni_method_call(self, _conn, _sender, _path, _iface, method_name, _params, invocation):
        if method_name in ("Activate", "SecondaryActivate"):
            LOG.info("托盘图标被点击，正在打开管理页面：%s", self.backend.base_url)
            threading.Thread(target=self._ensure_and_open, daemon=True).start()
        invocation.return_value(None)

    def _on_menu_get_property(self, _conn, _sender, _path, _iface, prop_name):
        GLib = self.GLib
        if prop_name == "Version":
            return GLib.Variant("u", 3)
        if prop_name == "TextDirection":
            return GLib.Variant("s", "ltr")
        if prop_name == "Status":
            return GLib.Variant("s", "normal")
        if prop_name == "IconThemePath":
            return GLib.Variant("as", [])
        return None

    def _on_menu_method_call(self, _conn, _sender, _path, _iface, method_name, params, invocation):
        GLib = self.GLib
        if method_name == "GetLayout":
            layout = self._build_menu_layout()
            invocation.return_value(GLib.Variant("(u(ia{sv}av))", (self._menu_revision, layout)))
            return
        if method_name == "GetGroupProperties":
            ids = list(params.unpack()[0])
            spec = dict(self._menu_items_spec())
            res = []
            for item_id in ids:
                if item_id in spec:
                    res.append((item_id, self._props_to_variant_dict(spec[item_id])))
            invocation.return_value(GLib.Variant("(a(ia{sv}))", (res,)))
            return
        if method_name == "GetProperty":
            item_id, prop_name = params.unpack()
            spec = dict(self._menu_items_spec())
            val = spec.get(item_id, {}).get(prop_name, "")
            if isinstance(val, bool):
                v = GLib.Variant("b", val)
            elif isinstance(val, int):
                v = GLib.Variant("i", val)
            else:
                v = GLib.Variant("s", str(val))
            invocation.return_value(GLib.Variant("(v)", (v,)))
            return
        if method_name == "Event":
            item_id, event_id, _data, _ts = params.unpack()
            if event_id == "clicked":
                self._handle_menu_click(item_id)
            invocation.return_value(None)
            return
        if method_name == "EventGroup":
            events = params.unpack()[0]
            for item_id, event_id, _data, _ts in events:
                if event_id == "clicked":
                    self._handle_menu_click(item_id)
            invocation.return_value(GLib.Variant("(ai)", ([],)))
            return
        if method_name == "AboutToShow":
            invocation.return_value(GLib.Variant("(b)", (False,)))
            return
        if method_name == "AboutToShowGroup":
            invocation.return_value(GLib.Variant("(aiai)", ([], [])))
            return
        invocation.return_value(None)

    def _ensure_and_open(self) -> None:
        self.backend.ensure_started(wait_seconds=5.0)
        open_management_ui(self.backend.base_url)

    def _handle_menu_click(self, item_id: int) -> None:
        if item_id == self.MENU_OPEN:
            threading.Thread(target=self._ensure_and_open, daemon=True).start()
        elif item_id == self.MENU_STYLE_LOGO:
            self._async_post("/api/config", {"style": "logo_carousel"})
        elif item_id == self.MENU_STYLE_COCKPIT:
            self._async_post("/api/config", {"style": "dual_arc_cockpit"})
        elif item_id == self.MENU_STYLE_CYBER:
            self._async_post("/api/config", {"style": "cyber_hud_grid"})
        elif item_id == self.MENU_STYLE_CUSTOM:
            self._async_post("/api/config", {"style": "custom"})
        elif item_id == self.MENU_SVC_START:
            self._async_post(f"/api/service/{LCD_UNIT}/start", {})
        elif item_id == self.MENU_SVC_RESTART:
            self._async_post(f"/api/service/{LCD_UNIT}/restart", {})
        elif item_id == self.MENU_SVC_STOP:
            self._async_post(f"/api/service/{LCD_UNIT}/stop", {})
        elif item_id == self.MENU_SVC_AUTOSTART:
            action = "disable" if self._lcd_enabled else "enable"
            self._async_post(f"/api/service/{LCD_UNIT}/{action}", {})
        elif item_id == self.MENU_QUIT:
            self.quit()

    def _async_post(self, path: str, payload: dict[str, Any]) -> None:
        def _worker():
            self.backend.request_json(path, method="POST", payload=payload, timeout=10.0)
            self._poll_once()

        threading.Thread(target=_worker, daemon=True).start()

    def _register_with_watcher(self) -> None:
        if self._conn is None:
            return
        try:
            self._conn.call_sync(
                WATCHER_BUS,
                WATCHER_PATH,
                WATCHER_IFACE,
                "RegisterStatusNotifierItem",
                self.GLib.Variant("(s)", (self.bus_name,)),
                None,
                self.Gio.DBusCallFlags.NONE,
                3000,
                None,
            )
            LOG.info("已向 StatusNotifierWatcher 注册托盘图标：%s", self.bus_name)
        except Exception as exc:
            LOG.warning("注册 StatusNotifierItem 暂未成功（等待托盘宿主就绪）：%s", exc)

    def _apply_health_update(self, health: dict[str, Any]) -> bool:
        lcd = health.get("lcd_service") or {}
        metrics = health.get("metrics") or {}
        new_active = bool(lcd.get("active"))
        new_enabled = bool(lcd.get("enabled"))
        if new_active:
            new_status = "active"
            svc_text = "运行中"
        elif lcd.get("active_state") == "failed":
            new_status = "failed"
            svc_text = "异常"
        else:
            new_status = "stopped"
            svc_text = "未运行"

        style_names = {
            "logo_carousel": "品牌徽标轮播",
            "dual_arc_cockpit": "双弧仪表驾驶舱",
            "cyber_hud_grid": "赛博四象限矩阵",
            "custom": "自定义 DIY",
        }
        new_style = str(health.get("style") or "logo_carousel")
        ct = metrics.get("cpu_temp")
        gt = metrics.get("gpu_temp")
        cl = metrics.get("cpu_load")
        gl = metrics.get("gpu_load")
        ct_s = "--" if ct is None else f"{round(ct)}°C"
        gt_s = "--" if gt is None else f"{round(gt)}°C"
        cl_s = "--" if cl is None else f"{round(cl)}%"
        gl_s = "--" if gl is None else f"{round(gl)}%"
        new_tip = (
            f"状态：{svc_text} ｜ 样式：{style_names.get(new_style, new_style)}\n"
            f"CPU {ct_s} ({cl_s}) · GPU {gt_s} ({gl_s}) — 左键打开管理页面"
        )

        icon_changed = new_status != self._status_key
        menu_changed = (
            new_active != self._lcd_active
            or new_enabled != self._lcd_enabled
            or new_style != self._active_style
        )
        tip_changed = new_tip != self._tooltip_body

        self._status_key = new_status
        self._lcd_active = new_active
        self._lcd_enabled = new_enabled
        self._active_style = new_style
        self._tooltip_body = new_tip

        if self._conn is not None:
            if icon_changed:
                self._conn.emit_signal(None, SNI_OBJECT_PATH, "org.kde.StatusNotifierItem", "NewIcon", None)
            if tip_changed:
                self._conn.emit_signal(None, SNI_OBJECT_PATH, "org.kde.StatusNotifierItem", "NewToolTip", None)
            if menu_changed:
                self._menu_revision += 1
                self._conn.emit_signal(
                    None,
                    MENU_OBJECT_PATH,
                    "com.canonical.dbusmenu",
                    "LayoutUpdated",
                    self.GLib.Variant("(ui)", (self._menu_revision, 0)),
                )
        return False

    def _poll_once(self) -> None:
        health = self.backend.request_json("/api/health", timeout=2.0)
        if health is not None:
            self.GLib.idle_add(self._apply_health_update, health)

    def _poll_loop(self) -> None:
        while not self._stop_event.is_set():
            self._poll_once()
            self._stop_event.wait(4.0)

    def start(self) -> None:
        self.backend.ensure_started(wait_seconds=6.0)

        sni_info = self.Gio.DBusNodeInfo.new_for_xml(SNI_INTROSPECTION_XML)
        menu_info = self.Gio.DBusNodeInfo.new_for_xml(DBUSMENU_INTROSPECTION_XML)

        def on_bus_acquired(conn, _name):
            self._conn = conn
            self._sni_reg_id = conn.register_object(
                SNI_OBJECT_PATH,
                sni_info.interfaces[0],
                self._on_sni_method_call,
                self._on_sni_get_property,
                None,
            )
            self._menu_reg_id = conn.register_object(
                MENU_OBJECT_PATH,
                menu_info.interfaces[0],
                self._on_menu_method_call,
                self._on_menu_get_property,
                None,
            )

        def on_name_acquired(_conn, _name):
            self._register_with_watcher()

        def on_watcher_appeared(_conn, _name, _owner):
            self._register_with_watcher()

        self._name_owner_id = self.Gio.bus_own_name(
            self.Gio.BusType.SESSION,
            self.bus_name,
            self.Gio.BusNameOwnerFlags.NONE,
            on_bus_acquired,
            on_name_acquired,
            None,
        )
        self._watcher_watch_id = self.Gio.bus_watch_name(
            self.Gio.BusType.SESSION,
            WATCHER_BUS,
            self.Gio.BusNameWatcherFlags.NONE,
            on_watcher_appeared,
            None,
        )

        self._stop_event.clear()
        self._poll_thread = threading.Thread(target=self._poll_loop, name="sama-tray-poll", daemon=True)
        self._poll_thread.start()

        try:
            import gi

            gi.require_version("GLibUnix", "2.0")
            from gi.repository import GLibUnix

            GLibUnix.signal_add(self.GLib.PRIORITY_DEFAULT, signal.SIGINT, self._on_signal)
            GLibUnix.signal_add(self.GLib.PRIORITY_DEFAULT, signal.SIGTERM, self._on_signal)
        except (ImportError, ValueError):
            self.GLib.unix_signal_add(self.GLib.PRIORITY_DEFAULT, signal.SIGINT, self._on_signal)
            self.GLib.unix_signal_add(self.GLib.PRIORITY_DEFAULT, signal.SIGTERM, self._on_signal)

        LOG.info("SAMA XW360W 系统托盘服务已启动（管理地址：%s）", self.backend.base_url)
        try:
            self.loop.run()
        finally:
            self._cleanup()

    def _on_signal(self):
        self.quit()
        return False

    def quit(self) -> None:
        self._stop_event.set()
        if self.loop.is_running():
            self.loop.quit()

    def _cleanup(self) -> None:
        self._stop_event.set()
        if self._watcher_watch_id:
            self.Gio.bus_unwatch_name(self._watcher_watch_id)
            self._watcher_watch_id = 0
        if self._conn is not None:
            if self._sni_reg_id:
                self._conn.unregister_object(self._sni_reg_id)
                self._sni_reg_id = 0
            if self._menu_reg_id:
                self._conn.unregister_object(self._menu_reg_id)
                self._menu_reg_id = 0
        if self._name_owner_id:
            self.Gio.bus_unown_name(self._name_owner_id)
            self._name_owner_id = 0
        self.backend.stop()
        LOG.info("系统托盘服务已退出")


def main() -> None:
    cfg = load_config(CONFIG_PATH)
    parser = argparse.ArgumentParser(prog="sama-lcd-tray", description="SAMA XW360W 系统托盘与管理入口服务")
    parser.add_argument("--host", default=cfg.get("manager_host", "127.0.0.1"))
    parser.add_argument("--port", type=int, default=int(cfg.get("manager_port", 18360)))
    args = parser.parse_args()

    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    try:
        service = SamaTrayService(host=args.host, port=args.port)
    except ImportError as exc:
        print(f"错误：系统托盘服务需要系统 PyGObject (python3-gi)：{exc}", file=sys.stderr)
        sys.exit(1)
    service.start()


if __name__ == "__main__":
    main()
