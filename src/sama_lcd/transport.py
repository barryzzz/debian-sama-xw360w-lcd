"""Bounded rev C probe and guarded access to the upstream display library."""

import logging
from pathlib import Path
import os
import re
import sys
import time

import serial
from PIL import Image

from .discovery import DEVICE_LINK, DeviceMismatch, DeviceUnavailable, inspect, inspect_wake

LOG = logging.getLogger(__name__)
VENDOR = Path(__file__).resolve().parents[2] / "vendor" / "turing_rev_c"
sys.path.insert(0, str(VENDOR))
from library.lcd.lcd_comm import Orientation  # noqa: E402
from library.lcd.lcd_comm_rev_c import Count, LcdCommRevC, SubRevision, Command  # noqa: E402

WAKE_ATTEMPTS = 10
DEFAULT_BRIGHTNESS = 85


def _clamp_brightness(level: int | None) -> int:
    if level is None:
        return DEFAULT_BRIGHTNESS
    return max(0, min(100, int(level)))


class ProtocolMismatch(RuntimeError):
    pass


class NoHelloResponse(ProtocolMismatch):
    """The verified device opened, but did not answer before the read timeout."""


def wake_if_sleeping(attempts: int = WAKE_ATTEMPTS) -> bool:
    """Poke the verified CT21INCH companion MCU if the display SoC is currently asleep."""
    try:
        inspect()
        return True
    except DeviceUnavailable:
        pass

    wake = inspect_wake()
    if wake is None:
        return False
    if not (wake.readable and wake.writable):
        raise PermissionError(f"屏幕处于休眠态，但无唤醒串口权限：{wake.link} -> {wake.target}")

    LOG.info("检测到水冷屏休眠唤醒口 %s，尝试唤醒屏幕…", wake.target)
    for _ in range(max(1, attempts)):
        try:
            with serial.Serial(str(wake.link), 115200, timeout=1, write_timeout=1, rtscts=True):
                pass
        except (serial.SerialException, OSError):
            pass
        time.sleep(1.0)
        try:
            inspect()
            time.sleep(1.0)
            return True
        except DeviceUnavailable:
            continue
    return False


def safe_open() -> serial.Serial:
    try:
        device = inspect()
    except DeviceUnavailable:
        if not wake_if_sleeping():
            raise
        device = inspect()
    if not (device.readable and device.writable):
        raise PermissionError(f"无目标串口读写权限：{DEVICE_LINK} -> {device.target}")
    port = serial.Serial(str(DEVICE_LINK), 115200, timeout=1, write_timeout=3, rtscts=True)
    try:
        reopened = inspect()
        if (reopened.target != device.target or
                os.fstat(port.fileno()).st_rdev != device.target.stat().st_rdev):
            raise DeviceMismatch("打开期间目标串口发生变化")
        return port
    except Exception:
        port.close()
        raise


def probe_serial(port: serial.Serial) -> tuple[str, int]:
    """Send upstream's rev C HELLO once, never retry on mismatch."""
    port.reset_input_buffer()
    hello = bytes(Command.HELLO.value).ljust(250, b"\x00")
    count = port.write(hello)
    if count != len(hello):
        raise ProtocolMismatch(f"HELLO 只写入 {count}/{len(hello)} 字节")
    response = port.read(23).decode("ascii", errors="replace").strip("\x00\r\n ")
    inspect()  # Distinguish a disconnect from an invalid protocol reply.
    if not response:
        raise NoHelloResponse("已确认的屏幕未应答 HELLO")
    match = re.fullmatch(r"chs_[\w]+\.dev\d+_rom\d+\.(\d+)", response)
    if not match:
        raise ProtocolMismatch(f"HELLO 应答不符合 rev C 格式：{response!r}")
    rom = int(match.group(1))
    if not 80 <= rom <= 100:
        raise ProtocolMismatch(f"ROM 版本异常：{rom}")
    return response, rom


def probe() -> tuple[str, int]:
    with safe_open() as port:
        return probe_serial(port)


class GuardedRevC(LcdCommRevC):
    def openSerial(self):
        self.lcd_serial = safe_open()


ORIENTATIONS = {
    "landscape": Orientation.LANDSCAPE,
    "portrait": Orientation.PORTRAIT,
    "reverse-landscape": Orientation.REVERSE_LANDSCAPE,
    "reverse-portrait": Orientation.REVERSE_PORTRAIT,
}


class ScreenSession:
    def __init__(self, orientation: Orientation | None = None, brightness: int | None = None):
        # PORTRAIT is 0, so do not use `or` here.
        self.orientation = Orientation.LANDSCAPE if orientation is None else orientation
        self.brightness = _clamp_brightness(brightness)

    def wake_display(self):
        """Exit built-in media mode, turn on backlight brightness, and apply orientation."""
        self.lcd.ScreenOn()
        self.lcd.SetBrightness(self.brightness)
        self.lcd.SetOrientation(self.orientation)

    def __enter__(self):
        self.lcd = GuardedRevC(com_port=str(DEVICE_LINK), display_width=480, display_height=480)
        try:
            self.response, rom = probe_serial(self.lcd.lcd_serial)
            self.lcd.sub_revision = SubRevision.REV_2INCH
            self.lcd.rom_version = rom
            self.wake_display()
            return self
        except Exception:
            self.lcd.closeSerial()
            raise

    def __exit__(self, *_):
        self.lcd.closeSerial()

    def _verify_open_device(self):
        device = inspect()  # Recheck the stable link before every frame.
        if os.fstat(self.lcd.lcd_serial.fileno()).st_rdev != device.target.stat().st_rdev:
            raise DeviceMismatch("打开的串口与当前稳定链接不一致")

    def show(self, image: Image.Image):
        if image.size != (480, 480):
            raise ValueError("当前候选协议仅允许 480×480 图像")
        self._verify_open_device()
        self.lcd.DisplayPILImage(image)
        Count.Start = 0

    def show_region(self, image: Image.Image, x: int, y: int):
        """Fast partial-region update using rev C UPDATE_BITMAP (~55 ms for telemetry/logo)."""
        if x < 0 or y < 0 or image.width <= 0 or image.height <= 0:
            raise ValueError("局部更新区域坐标或尺寸非法")
        if x + image.width > 480 or y + image.height > 480:
            raise ValueError("局部更新区域超出 480×480 范围")
        self._verify_open_device()
        self.lcd.DisplayPILImage(image, x=x, y=y)

