import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from sama_lcd.metrics import (
    CpuPackagePower,
    CpuTimes,
    GpuMetrics,
    MetricsSampler,
    cpu_opt_rpm,
    cpu_percent,
    cpu_times,
    gpu_metrics,
    tctl_celsius,
)


class MetricsTest(unittest.TestCase):
    def test_tctl_uses_label_and_millidegrees(self):
        with tempfile.TemporaryDirectory() as tmp:
            node = Path(tmp) / "hwmon1"
            node.mkdir()
            (node / "name").write_text("k10temp\n")
            (node / "temp1_label").write_text("Tccd1\n")
            (node / "temp1_input").write_text("32000\n")
            (node / "temp2_label").write_text("Tctl\n")
            (node / "temp2_input").write_text("40900\n")
            self.assertEqual(tctl_celsius(Path(tmp)), 40.9)

    def test_no_sensor_is_unknown(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.assertIsNone(tctl_celsius(Path(tmp)))

    def test_intel_coretemp_package_fallback(self):
        with tempfile.TemporaryDirectory() as tmp:
            node = Path(tmp) / "hwmon7"
            node.mkdir()
            (node / "name").write_text("coretemp\n")
            (node / "temp1_label").write_text("Package id 0\n")
            (node / "temp1_input").write_text("34000\n")
            (node / "temp2_label").write_text("Core 0\n")
            (node / "temp2_input").write_text("31000\n")
            self.assertEqual(tctl_celsius(Path(tmp)), 34.0)

    def test_cpu_opt_uses_asusec_and_exact_label(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            wrong = root / "hwmon1"
            wrong.mkdir()
            (wrong / "name").write_text("nct6799\n")
            (wrong / "fan1_label").write_text("CPU_Opt\n")
            (wrong / "fan1_input").write_text("600\n")
            ec = root / "hwmon11"
            ec.mkdir()
            (ec / "name").write_text("asusec\n")
            (ec / "fan1_label").write_text("CPU_Fan\n")
            (ec / "fan1_input").write_text("600\n")
            (ec / "fan2_label").write_text("CPU_Opt\n")
            (ec / "fan2_input").write_text("2510\n")
            self.assertEqual(cpu_opt_rpm(root), 2510)
            (ec / "fan2_input").unlink()
            self.assertIsNone(cpu_opt_rpm(root))

    def test_cpu_total_excludes_guest_double_count(self):
        with tempfile.TemporaryDirectory() as tmp:
            stat = Path(tmp) / "stat"
            stat.write_text("cpu  10 1 3 20 2 1 1 0 5 0\n")
            self.assertEqual(cpu_times(stat), CpuTimes(38, 22))

    def test_cpu_delta(self):
        self.assertEqual(cpu_percent(CpuTimes(100, 40), CpuTimes(200, 65)), 75.0)
        self.assertIsNone(cpu_percent(None, CpuTimes(200, 65)))

    def test_package_power_uses_energy_delta_and_wraps_counter(self):
        with tempfile.TemporaryDirectory() as tmp:
            zone = Path(tmp) / "intel-rapl:0"
            zone.mkdir()
            (zone / "name").write_text("package-0\n")
            (zone / "max_energy_range_uj").write_text("100000000\n")
            energy = zone / "energy_uj"
            energy.write_text("90000000\n")
            sampler = CpuPackagePower(Path(tmp))
            self.assertIsNone(sampler.sample(now=1.0))
            energy.write_text("20000000\n")
            self.assertAlmostEqual(sampler.sample(now=2.0), 30.0)
            energy.write_text("45000000\n")
            self.assertAlmostEqual(sampler.sample(now=3.0), 25.0)

    def test_package_power_missing_sensor_is_unknown(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.assertIsNone(CpuPackagePower(Path(tmp)).sample(now=1.0))

    def test_coretemp_falls_back_to_max_core_temp(self):
        with tempfile.TemporaryDirectory() as tmp:
            node = Path(tmp) / "hwmon5"
            node.mkdir()
            (node / "name").write_text("coretemp\n")
            (node / "temp2_label").write_text("Core 0\n")
            (node / "temp2_input").write_text("36000\n")
            (node / "temp3_label").write_text("Core 1\n")
            (node / "temp3_input").write_text("41000\n")
            self.assertEqual(tctl_celsius(Path(tmp)), 41.0)

    def test_nvidia_gpu_metrics_tolerates_na_fields(self):
        completed = subprocess.CompletedProcess(
            args=["nvidia-smi"],
            returncode=0,
            stdout="NVIDIA GeForce RTX 4070 Ti SUPER, 35.5, 18, 2100, [N/A], 1024, 16384\n",
        )
        with patch("sama_lcd.metrics.subprocess.run", return_value=completed):
            gpu = gpu_metrics(nvidia_smi="/usr/bin/nvidia-smi")
        self.assertEqual(gpu.name, "NVIDIA GeForce RTX 4070 Ti SUPER")
        self.assertEqual(gpu.temp_c, 35.5)
        self.assertEqual(gpu.utilization, 18.0)
        self.assertEqual(gpu.clock_mhz, 2100.0)
        self.assertIsNone(gpu.power_w)
        self.assertAlmostEqual(gpu.memory_percent, 6.25)

    def test_sysfs_gpu_metrics_fallback(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            drm = root / "drm"
            hwmon = root / "hwmon"
            card_dev = drm / "card0" / "device"
            card_dev.mkdir(parents=True)
            (card_dev / "gpu_busy_percent").write_text("47\n")
            gpu_hw = hwmon / "hwmon2"
            gpu_hw.mkdir(parents=True)
            (gpu_hw / "name").write_text("amdgpu\n")
            (gpu_hw / "temp1_label").write_text("edge\n")
            (gpu_hw / "temp1_input").write_text("52000\n")
            gpu = gpu_metrics(drm_root=drm, hwmon_root=hwmon, nvidia_smi="")
            self.assertEqual(gpu.name, "amdgpu")
            self.assertEqual(gpu.utilization, 47.0)
            self.assertEqual(gpu.temp_c, 52.0)

    def test_metrics_sampler_caches_within_interval_and_primes_cpu(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            stat = root / "stat"
            stat.write_text("cpu  100 0 0 100 0 0 0 0 0 0\n")
            hwmon = root / "hwmon"
            hwmon.mkdir()
            sampler = MetricsSampler(interval=1.0, hwmon_root=hwmon, proc_stat=stat, drm_root=root / "drm")
            sampler.prime()
            stat.write_text("cpu  130 0 0 170 0 0 0 0 0 0\n")
            with patch("sama_lcd.metrics.gpu_metrics", return_value=GpuMetrics(name="RTX", temp_c=33.0, utilization=12.0)):
                first = sampler.sample(now=10.0)
                stat.write_text("cpu  200 0 0 200 0 0 0 0 0 0\n")
                cached = sampler.sample(now=10.4)
                refreshed = sampler.sample(now=11.1)
            self.assertAlmostEqual(first.cpu_load, 30.0)
            self.assertEqual(first.gpu_load, 12.0)
            self.assertEqual(first.gpu_temp, 33.0)
            self.assertEqual(cached, first)
            self.assertAlmostEqual(refreshed.cpu_load, 70.0)


if __name__ == "__main__":
    unittest.main()

