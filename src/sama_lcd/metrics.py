"""CPU, GPU, and thermal metrics from Linux kernel interfaces and nvidia-smi."""

from dataclasses import dataclass
from pathlib import Path
import shutil
import subprocess
import time

HWMON = Path("/sys/class/hwmon")
DRM = Path("/sys/class/drm")
PROC_STAT = Path("/proc/stat")
POWERCAP = Path("/sys/class/powercap")


class CpuPackagePower:
    """Average package watts from successive RAPL energy counter readings."""

    def __init__(self, root: Path = POWERCAP):
        self.root = root
        self.zone = None
        self.maximum = None
        self.previous = None

    def sample(self, now: float | None = None) -> float | None:
        now = time.monotonic() if now is None else now
        try:
            if self.zone is None:
                for zone in sorted(self.root.glob("intel-rapl:*")):
                    if zone.name.count(":") == 1 and zone.joinpath("name").read_text().strip().startswith("package-"):
                        self.zone = zone
                        self.maximum = int(zone.joinpath("max_energy_range_uj").read_text())
                        break
            if self.zone is None or not self.maximum or self.maximum <= 0:
                return None
            energy = int(self.zone.joinpath("energy_uj").read_text())
        except (OSError, ValueError):
            self.previous = None
            return None

        previous, self.previous = self.previous, (now, energy)
        if previous is None:
            return None
        elapsed = now - previous[0]
        if not 0 < elapsed <= 60:
            return None
        delta = (energy - previous[1]) % self.maximum
        watts = delta / elapsed / 1_000_000
        return watts if watts <= 1000 else None


def _temp_label(node: Path, *label_texts: str) -> float | None:
    try:
        labels = {}
        for label in node.glob("temp*_label"):
            labels[label.read_text().strip()] = label
        for wanted in label_texts:
            label = labels.get(wanted)
            if label is None:
                continue
            milli = int(label.with_name(label.name.replace("_label", "_input")).read_text())
            return milli / 1000
    except (OSError, ValueError):
        return None
    return None


def _max_temp_input(node: Path) -> float | None:
    readings = []
    for path in sorted(node.glob("temp*_input")):
        try:
            readings.append(int(path.read_text()) / 1000)
        except (OSError, ValueError):
            continue
    return max(readings) if readings else None


def tctl_celsius(hwmon_root: Path = HWMON) -> float | None:
    """CPU temperature; AMD k10temp/zenpower first, Intel coretemp package second."""
    coretemp: float | None = None
    for node in sorted(hwmon_root.glob("hwmon*")):
        try:
            name = (node / "name").read_text().strip()
        except OSError:
            continue
        if name in ("k10temp", "zenpower"):
            value = _temp_label(node, "Tctl", "Tdie")
            if value is not None:
                return value
        elif name == "coretemp" and coretemp is None:
            coretemp = _temp_label(node, "Package id 0") or _max_temp_input(node)
    return coretemp


def cpu_opt_rpm(hwmon_root: Path = HWMON) -> int | None:
    """Read the ASUS EC CPU_Opt fan header used by the water pump."""
    for node in sorted(hwmon_root.glob("hwmon*")):
        try:
            if (node / "name").read_text().strip() != "asusec":
                continue
            for label in node.glob("fan*_label"):
                if label.read_text().strip() == "CPU_Opt":
                    rpm = int(label.with_name(label.name.replace("_label", "_input")).read_text())
                    if rpm >= 0:
                        return rpm
        except (OSError, ValueError):
            continue
    return None


@dataclass(frozen=True)
class CpuTimes:
    total: int
    idle: int


def cpu_times(proc_stat: Path = PROC_STAT) -> CpuTimes | None:
    try:
        with proc_stat.open() as source:
            first = source.readline().split()
        if first[0] != "cpu" or len(first) < 9:
            return None
        fields = [int(x) for x in first[1:]]
        # guest/guest_nice are already included in user/nice by the kernel.
        return CpuTimes(sum(fields[:8]), fields[3] + fields[4])
    except (OSError, ValueError, IndexError):
        return None


def cpu_percent(before: CpuTimes | None, after: CpuTimes | None) -> float | None:
    if before is None or after is None:
        return None
    delta_total = after.total - before.total
    delta_idle = after.idle - before.idle
    if delta_total <= 0 or not 0 <= delta_idle <= delta_total:
        return None
    return max(0.0, min(100.0, 100.0 * (delta_total - delta_idle) / delta_total))


@dataclass(frozen=True)
class GpuMetrics:
    name: str | None = None
    temp_c: float | None = None
    utilization: float | None = None
    clock_mhz: float | None = None
    power_w: float | None = None
    memory_percent: float | None = None


def _parse_float(raw: str) -> float | None:
    text = raw.strip()
    if not text or text.upper() in ("N/A", "[N/A]", "[NOT SUPPORTED]"):
        return None
    try:
        return float(text)
    except ValueError:
        return None


def _nvidia_gpu_metrics(binary: str | None = None) -> GpuMetrics | None:
    exe = binary if binary is not None else shutil.which("nvidia-smi")
    if not exe:
        return None
    try:
        result = subprocess.run(
            [
                exe,
                "--query-gpu=name,temperature.gpu,utilization.gpu,clocks.gr,power.draw,memory.used,memory.total",
                "--format=csv,noheader,nounits",
            ],
            capture_output=True,
            text=True,
            timeout=0.8,
            check=True,
        )
        lines = [line.strip() for line in result.stdout.splitlines() if line.strip()]
        if not lines:
            return None
        parts = [part.strip() for part in lines[0].split(",")]
        if len(parts) < 7:
            return None
        name = parts[0] or None
        temp = _parse_float(parts[1])
        util = _parse_float(parts[2])
        clock = _parse_float(parts[3])
        power = _parse_float(parts[4])
        mem_used = _parse_float(parts[5])
        mem_total = _parse_float(parts[6])
        mem_pct = (
            max(0.0, min(100.0, 100.0 * mem_used / mem_total))
            if mem_used is not None and mem_total is not None and mem_total > 0
            else None
        )
        if util is not None:
            util = max(0.0, min(100.0, util))
        return GpuMetrics(
            name=name,
            temp_c=temp,
            utilization=util,
            clock_mhz=clock,
            power_w=power,
            memory_percent=mem_pct,
        )
    except (OSError, subprocess.SubprocessError):
        return None


def _sysfs_gpu_metrics(drm_root: Path = DRM, hwmon_root: Path = HWMON) -> GpuMetrics | None:
    utilization: float | None = None
    for card in sorted(drm_root.glob("card[0-9]*")):
        if "-" in card.name:
            continue
        busy = card / "device" / "gpu_busy_percent"
        if busy.exists():
            try:
                utilization = max(0.0, min(100.0, float(busy.read_text().strip())))
                break
            except (OSError, ValueError):
                continue

    temp_c: float | None = None
    driver_name: str | None = None
    for node in sorted(hwmon_root.glob("hwmon*")):
        try:
            name = (node / "name").read_text().strip()
        except OSError:
            continue
        if name in ("amdgpu", "radeon", "nouveau", "xe", "i915"):
            temp_c = _temp_label(node, "edge", "junction", "temp1") or _max_temp_input(node)
            if temp_c is not None:
                driver_name = name
                break

    if utilization is None and temp_c is None:
        return None
    return GpuMetrics(name=driver_name, temp_c=temp_c, utilization=utilization)


def gpu_metrics(drm_root: Path = DRM, hwmon_root: Path = HWMON, nvidia_smi: str | None = None) -> GpuMetrics:
    """Read primary GPU telemetry via nvidia-smi, falling back to Linux DRM/hwmon sysfs."""
    nvidia = _nvidia_gpu_metrics(nvidia_smi)
    if nvidia is not None:
        return nvidia
    sysfs = _sysfs_gpu_metrics(drm_root, hwmon_root)
    return sysfs if sysfs is not None else GpuMetrics()


@dataclass(frozen=True)
class SystemMetrics:
    cpu_temp: float | None = None
    cpu_load: float | None = None
    gpu_temp: float | None = None
    gpu_load: float | None = None
    gpu_name: str | None = None


class MetricsSampler:
    """Rate-limited CPU/GPU/temperature sampler for animation-rate render loops."""

    def __init__(self, interval: float = 1.0, hwmon_root: Path = HWMON,
                 proc_stat: Path = PROC_STAT, drm_root: Path = DRM):
        self.interval = max(0.2, float(interval))
        self.hwmon_root = hwmon_root
        self.proc_stat = proc_stat
        self.drm_root = drm_root
        self._prev_cpu: CpuTimes | None = None
        self._last_sampled: float | None = None
        self._cached = SystemMetrics()

    def prime(self) -> None:
        """Capture an initial CPU jiffies snapshot so the first frame has a real CPU %."""
        self._prev_cpu = cpu_times(self.proc_stat)

    def sample(self, now: float | None = None, force: bool = False) -> SystemMetrics:
        now = time.monotonic() if now is None else now
        if not force and self._last_sampled is not None and (now - self._last_sampled) < self.interval:
            return self._cached

        current_cpu = cpu_times(self.proc_stat)
        load = cpu_percent(self._prev_cpu, current_cpu)
        if current_cpu is not None:
            self._prev_cpu = current_cpu

        cpu_temp = tctl_celsius(self.hwmon_root)
        gpu = gpu_metrics(self.drm_root, self.hwmon_root)
        self._cached = SystemMetrics(
            cpu_temp=cpu_temp,
            cpu_load=load,
            gpu_temp=gpu.temp_c,
            gpu_load=gpu.utilization,
            gpu_name=gpu.name,
        )
        self._last_sampled = now
        return self._cached


