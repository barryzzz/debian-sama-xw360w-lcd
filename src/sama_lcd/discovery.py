"""Read-only validation of the allowed USB serial interfaces (display SoC and wake MCU)."""

from dataclasses import dataclass
import os
from pathlib import Path

DEVICE_LINK = Path("/dev/serial/by-id/usb-Android_Android_20080411-if00")
EXPECTED = {"idVendor": "1d6b", "idProduct": "0121", "serial": "20080411"}

WAKE_LINK = Path("/dev/serial/by-id/usb-Turing_UsbMonitor_CT21INCH-if00")
WAKE_EXPECTED = {"idVendor": "1a86", "idProduct": "ca21", "serial": "ct21inch"}


class DeviceMismatch(RuntimeError):
    pass


class DeviceUnavailable(DeviceMismatch):
    """The exact by-id link is temporarily absent, e.g. during replug or sleep."""


@dataclass(frozen=True)
class Device:
    link: Path
    target: Path
    usb_path: Path
    readable: bool
    writable: bool


def _inspect_link(link: Path, expected: dict[str, str]) -> Device:
    if not link.is_symlink():
        raise DeviceUnavailable(f"指定设备链接不存在：{link}")
    try:
        target = link.resolve(strict=True)
    except OSError as exc:
        raise DeviceUnavailable(f"目标设备暂不可用：{exc}") from exc
    if not target.name.startswith("ttyACM"):
        raise DeviceMismatch(f"链接目标异常：{target}")
    sys_tty = Path("/sys/class/tty") / target.name / "device"
    try:
        interface = sys_tty.resolve(strict=True)
        if (interface / "bInterfaceNumber").read_text().strip().lower() != "00":
            raise DeviceMismatch("目标不是 USB 接口 00")
        driver = (interface / "driver").resolve(strict=True)
        if driver.name != "cdc_acm":
            raise DeviceMismatch(f"驱动不匹配：{driver.name}")
        usb = next(p for p in interface.parents if (p / "idVendor").exists())
        found = {key: (usb / key).read_text().strip().lower() for key in expected}
    except (OSError, StopIteration) as exc:
        raise DeviceMismatch(f"无法从 sysfs 核实目标设备：{exc}") from exc
    if found != expected:
        raise DeviceMismatch(f"USB 身份不匹配：{found}")
    return Device(link, target, usb, os.access(target, os.R_OK), os.access(target, os.W_OK))


def inspect() -> Device:
    return _inspect_link(DEVICE_LINK, EXPECTED)


def inspect_wake() -> Device | None:
    """Return the verified companion wake MCU if present, otherwise None."""
    try:
        return _inspect_link(WAKE_LINK, WAKE_EXPECTED)
    except DeviceMismatch:
        return None

