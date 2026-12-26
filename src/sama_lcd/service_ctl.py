"""Systemd user service lifecycle, autostart management, logs, and hardware inspection."""

from __future__ import annotations

from pathlib import Path
import shutil
import subprocess
from typing import Any

from .config import PROJECT_ROOT
from .discovery import DeviceMismatch, DeviceUnavailable, inspect, inspect_wake

LCD_SERVICE = "sama-xw360w-lcd.service"
TRAY_SERVICE = "sama-xw360w-lcd-tray.service"
ALLOWED_SERVICES = (LCD_SERVICE, TRAY_SERVICE)
ALLOWED_ACTIONS = ("start", "stop", "restart", "enable", "disable")


def _systemd_user_dir() -> Path:
    return Path.home() / ".config" / "systemd" / "user"


def _run_cmd(args: list[str], timeout: float = 10.0) -> subprocess.CompletedProcess[str]:
    return subprocess.run(args, capture_output=True, text=True, timeout=timeout)


def get_service_status(unit: str = LCD_SERVICE) -> dict[str, Any]:
    if unit not in ALLOWED_SERVICES:
        raise ValueError(f"不支持的服务单元：{unit}")
    unit_file = _systemd_user_dir() / unit
    info: dict[str, Any] = {
        "unit": unit,
        "installed": unit_file.exists() or unit_file.is_symlink(),
        "active": False,
        "active_state": "unknown",
        "sub_state": "unknown",
        "enabled": False,
        "unit_file_state": "unknown",
        "main_pid": None,
        "started_at": "",
        "error": None,
    }
    if not shutil.which("systemctl"):
        info["error"] = "未检测到 systemctl"
        return info
    try:
        res = _run_cmd(
            [
                "systemctl",
                "--user",
                "show",
                unit,
                "--no-pager",
                "--property=LoadState,ActiveState,SubState,UnitFileState,MainPID,ActiveEnterTimestamp",
            ],
            timeout=5.0,
        )
        props: dict[str, str] = {}
        for line in res.stdout.splitlines():
            if "=" in line:
                k, v = line.split("=", 1)
                props[k.strip()] = v.strip()
        load_state = props.get("LoadState", "")
        active_state = props.get("ActiveState", "inactive")
        sub_state = props.get("SubState", "dead")
        file_state = props.get("UnitFileState", "disabled")
        pid_raw = props.get("MainPID", "0")
        pid = int(pid_raw) if pid_raw.isdigit() and int(pid_raw) > 0 else None

        info["installed"] = info["installed"] or (load_state == "loaded")
        info["active_state"] = active_state
        info["sub_state"] = sub_state
        info["active"] = active_state == "active"
        info["unit_file_state"] = file_state
        info["enabled"] = file_state in ("enabled", "enabled-runtime", "static")
        info["main_pid"] = pid
        info["started_at"] = props.get("ActiveEnterTimestamp", "")
        if res.returncode != 0 and res.stderr.strip():
            info["error"] = res.stderr.strip()
    except (OSError, subprocess.SubprocessError) as exc:
        info["error"] = str(exc)
    return info


def control_service(unit: str, action: str) -> dict[str, Any]:
    if unit not in ALLOWED_SERVICES:
        raise ValueError(f"不支持的服务单元：{unit}")
    if action not in ALLOWED_ACTIONS:
        raise ValueError(f"不支持的服务操作：{action}")
    if not shutil.which("systemctl"):
        return {"ok": False, "message": "系统未安装 systemctl", "status": get_service_status(unit)}
    try:
        res = _run_cmd(["systemctl", "--user", action, unit], timeout=12.0)
        ok = res.returncode == 0
        msg = (res.stderr or res.stdout).strip() or f"{unit} 已执行 {action}"
        return {"ok": ok, "message": msg, "status": get_service_status(unit)}
    except (OSError, subprocess.SubprocessError) as exc:
        return {"ok": False, "message": str(exc), "status": get_service_status(unit)}


def render_unit_content(unit: str, project_root: Path = PROJECT_ROOT) -> str:
    root = str(project_root.resolve())
    if unit == LCD_SERVICE:
        return (
            "[Unit]\n"
            "Description=SAMA XW360W LCD system monitor (Presets & DIY dashboard)\n"
            "After=graphical-session.target\n"
            "PartOf=graphical-session.target\n\n"
            "[Service]\n"
            "Type=simple\n"
            f"WorkingDirectory={root}\n"
            f"ExecStart={root}/run.sh run\n"
            "KillSignal=SIGTERM\n"
            "TimeoutStopSec=5\n\n"
            "[Install]\n"
            "WantedBy=graphical-session.target\n"
        )
    if unit == TRAY_SERVICE:
        return (
            "[Unit]\n"
            "Description=SAMA XW360W LCD system tray & management console\n"
            "After=graphical-session.target\n"
            "PartOf=graphical-session.target\n\n"
            "[Service]\n"
            "Type=simple\n"
            f"WorkingDirectory={root}\n"
            f"ExecStart={root}/tray.sh\n"
            "Restart=on-failure\n"
            "RestartSec=3\n"
            "KillSignal=SIGTERM\n"
            "TimeoutStopSec=5\n\n"
            "[Install]\n"
            "WantedBy=graphical-session.target\n"
        )
    raise ValueError(f"不支持的服务单元：{unit}")


def install_user_services(project_root: Path = PROJECT_ROOT) -> dict[str, Any]:
    """Install/update both systemd user unit files with current project path and reload daemon."""
    unit_dir = _systemd_user_dir()
    unit_dir.mkdir(parents=True, exist_ok=True)
    written = []
    for unit in ALLOWED_SERVICES:
        target = unit_dir / unit
        if target.is_symlink():
            target.unlink()
        target.write_text(render_unit_content(unit, project_root), encoding="utf-8")
        written.append(str(target))

    reloaded = False
    msg = "服务文件已更新"
    if shutil.which("systemctl"):
        try:
            res = _run_cmd(["systemctl", "--user", "daemon-reload"], timeout=10.0)
            reloaded = res.returncode == 0
            if not reloaded and res.stderr.strip():
                msg = f"服务文件已写入，但 daemon-reload 失败：{res.stderr.strip()}"
        except (OSError, subprocess.SubprocessError) as exc:
            msg = f"服务文件已写入，但 daemon-reload 异常：{exc}"
    return {
        "ok": True,
        "reloaded": reloaded,
        "written": written,
        "message": msg,
        "services": {u: get_service_status(u) for u in ALLOWED_SERVICES},
    }


def read_service_logs(unit: str = LCD_SERVICE, lines: int = 60) -> dict[str, Any]:
    if unit not in ALLOWED_SERVICES:
        raise ValueError(f"不支持的服务单元：{unit}")
    lines = max(10, min(300, int(lines)))
    if not shutil.which("journalctl"):
        return {"ok": False, "lines": [], "error": "未检测到 journalctl"}
    try:
        res = _run_cmd(
            ["journalctl", "--user", "-u", unit, "-n", str(lines), "--no-pager", "-o", "short-iso"],
            timeout=6.0,
        )
        output = res.stdout.splitlines() if res.stdout else []
        return {"ok": res.returncode == 0, "lines": output, "error": res.stderr.strip() or None}
    except (OSError, subprocess.SubprocessError) as exc:
        return {"ok": False, "lines": [], "error": str(exc)}


def inspect_hardware() -> dict[str, Any]:
    """Read-only USB hardware summary for the management dashboard."""
    display_info: dict[str, Any] = {"connected": False, "detail": ""}
    try:
        dev = inspect()
        display_info = {
            "connected": True,
            "link": str(dev.link),
            "target": str(dev.target),
            "readable": dev.readable,
            "writable": dev.writable,
            "detail": f"{dev.target.name} ({'可读写' if dev.readable and dev.writable else '权限不足'})",
        }
    except DeviceUnavailable as exc:
        display_info = {"connected": False, "sleeping": True, "detail": str(exc)}
    except DeviceMismatch as exc:
        display_info = {"connected": False, "sleeping": False, "detail": str(exc)}

    wake = inspect_wake()
    wake_info = (
        {
            "present": True,
            "target": str(wake.target),
            "readable": wake.readable,
            "writable": wake.writable,
        }
        if wake is not None
        else {"present": False}
    )
    return {"display": display_info, "wake": wake_info}
