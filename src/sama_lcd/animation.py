"""Loop a static 480x480 logo with an About-style diagonal sheen."""

import logging
import time

import numpy as np
import serial
from PIL import Image

from .discovery import DeviceMismatch, DeviceUnavailable
from .transport import NoHelloResponse, ProtocolMismatch, ScreenSession

LOG = logging.getLogger(__name__)

SIZE = 480
SLANT = 0.7
HALF_WIDTH = 70.0
HIGHLIGHT = 230.0
SWEEP_SECONDS = 1.4
REST_SECONDS = 0.3
HELLO_ATTEMPTS = 10


def load(path):
    """Return the base image, its logo mask, and the sheen travel range."""
    with Image.open(path) as source:
        image = source.convert("RGB").resize((SIZE, SIZE), Image.Resampling.LANCZOS)
    base = np.asarray(image, dtype=np.float32)
    background = base[0, 0]
    mask = (np.abs(base - background).max(axis=2) > 24).astype(np.float32)
    yy, xx = np.mgrid[0:SIZE, 0:SIZE].astype(np.float32)
    position = xx + yy * SLANT
    covered = position[mask > 0]
    start = float(covered.min()) - HALF_WIDTH if covered.size else -HALF_WIDTH
    end = float(covered.max()) + HALF_WIDTH if covered.size else SIZE * (1 + SLANT) + HALF_WIDTH
    return base, mask, position, start, end


def render(base, mask, position, center):
    intensity = np.clip(1.0 - np.abs(position - center) / HALF_WIDTH, 0.0, 1.0)
    intensity = intensity * intensity * (3.0 - 2.0 * intensity)
    pixel = np.clip(base + (intensity * HIGHLIGHT)[..., None] * mask[..., None], 0, 255)
    return Image.fromarray(pixel.astype(np.uint8), "RGB")


def run(path, orientation=None, fps=2.8, sweep=SWEEP_SECONDS, rest=REST_SECONDS, brightness=None):
    base, mask, position, start, end = load(path)
    base_image = Image.fromarray(base.astype(np.uint8), "RGB")
    period = max(0.34, 1.0 / fps)
    cycle = sweep + rest
    started = time.monotonic()
    unanswered_hello = 0
    while True:
        try:
            with ScreenSession(orientation, brightness=brightness) as screen:
                unanswered_hello = 0
                LOG.info("屏幕已连接：%s", screen.response)
                screen.show(base_image)
                shown_base = True
                while True:
                    frame_started = time.monotonic()
                    phase = (frame_started - started) % cycle
                    if phase < sweep:
                        center = start + (end - start) * phase / sweep
                        screen.show(render(base, mask, position, center))
                        shown_base = False
                    elif not shown_base:
                        screen.show(base_image)
                        shown_base = True
                    time.sleep(max(0.0, period - (time.monotonic() - frame_started)))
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
