"""Unit & integration tests for presets, DIY renderer, config, web manager API, and tray."""

from __future__ import annotations

import base64
from datetime import datetime
import io
import json
from pathlib import Path
import tempfile
import threading
import unittest
from unittest.mock import MagicMock, patch
from urllib.request import Request, urlopen

from PIL import Image

from sama_lcd import app
from sama_lcd.config import load_config, normalize_config, save_config
from sama_lcd.diy import (
    CustomLayoutRenderer,
    delete_layout,
    list_layouts,
    load_layout,
    make_template_layout,
    save_layout,
)
from sama_lcd.metrics import SystemMetrics, memory_metrics
from sama_lcd.styles import PRESETS, CyberHudGridStyle, DualArcCockpitStyle, build_style_renderer
from sama_lcd.tray import DBUSMENU_INTROSPECTION_XML, SNI_INTROSPECTION_XML, build_icon_pixmaps
from sama_lcd.web_server import LiveMetricsBroker, ManagerServer


class IterationFeatureTest(unittest.TestCase):
    def _sample_metrics(self) -> SystemMetrics:
        return SystemMetrics(
            cpu_temp=54.2,
            cpu_load=43.8,
            gpu_temp=48.5,
            gpu_load=67.3,
            gpu_name="RTX 4070 Ti SUPER",
            ram_percent=52.1,
            ram_used_gb=16.7,
            ram_total_gb=32.0,
            cpu_power_w=58.4,
            gpu_power_w=142.0,
            gpu_clock_mhz=2460.0,
            gpu_mem_percent=38.0,
            cpu_clock_mhz=4850.0,
            pump_rpm=2650,
            disk_percent=49.0,
        )

    def _sample_history(self) -> dict[str, list[float]]:
        return {
            "cpu_load": [20, 28, 34, 41, 38, 49, 55, 44],
            "gpu_load": [12, 22, 35, 50, 62, 68, 64, 67],
            "cpu_temp": [42, 45, 47, 50, 52, 54, 53, 54],
            "gpu_temp": [35, 38, 41, 44, 46, 48, 48, 49],
            "ram_percent": [45, 47, 48, 50, 51, 52, 52, 52],
        }

    def test_config_normalization_and_atomic_save(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg_path = Path(tmp) / "config.json"
            # Legacy config without "style" infers logo_carousel
            cfg_path.write_text(json.dumps({"logo": "assets/about-logo.png", "brightness": 120}))
            loaded = load_config(cfg_path)
            self.assertEqual(loaded["style"], "logo_carousel")
            self.assertEqual(loaded["brightness"], 100)
            self.assertEqual(loaded["sample_interval"], 1.0)

            saved = save_config(
                {"style": "dual_arc_cockpit", "sample_interval": 0.5, "fps": 14, "startup_delay": 5},
                cfg_path,
            )
            self.assertEqual(saved["style"], "dual_arc_cockpit")
            self.assertEqual(saved["sample_interval"], 0.5)
            self.assertEqual(saved["fps"], 14.0)
            self.assertEqual(saved["startup_delay"], 5.0)
            self.assertEqual(load_config(cfg_path)["style"], "dual_arc_cockpit")

            # Invalid values clamp safely
            clamped = normalize_config({"sample_interval": 0.01, "fps": 999, "orientation": "invalid"})
            self.assertEqual(clamped["sample_interval"], 0.25)
            self.assertEqual(clamped["fps"], 24.0)
            self.assertEqual(clamped["orientation"], "portrait")

    def test_memory_metrics_parses_proc_meminfo(self):
        with tempfile.TemporaryDirectory() as tmp:
            meminfo = Path(tmp) / "meminfo"
            meminfo.write_text("MemTotal:       32768000 kB\nMemAvailable:   16384000 kB\n")
            pct, used, total = memory_metrics(meminfo)
            self.assertAlmostEqual(pct, 50.0, places=2)
            self.assertGreater(total, 30.0)
            self.assertAlmostEqual(used, total / 2.0, places=2)

    def test_three_presets_render_distinct_480x480_frames(self):
        self.assertEqual(len(PRESETS), 3)
        metrics = self._sample_metrics()
        history = self._sample_history()
        fixed_now = datetime(2026, 12, 26, 20, 35, 12)

        with tempfile.TemporaryDirectory() as tmp:
            logo = Path(tmp) / "logo.png"
            img_logo = Image.new("RGB", (480, 480), "#101922")
            img_logo.paste("#9ece6a", (140, 80, 340, 380))
            img_logo.save(logo)

            r1 = build_style_renderer("logo_carousel", logo_path=logo)
            r2 = DualArcCockpitStyle()
            r3 = CyberHudGridStyle()

            f1 = r1.render(metrics, slide="cpu")
            f2 = r2.render(metrics, history=history, now=fixed_now)
            f3 = r3.render(metrics, history=history, now=fixed_now)

            for f in (f1, f2, f3):
                self.assertEqual(f.size, (480, 480))
                self.assertEqual(f.mode, "RGB")

            self.assertNotEqual(f1.tobytes(), f2.tobytes())
            self.assertNotEqual(f2.tobytes(), f3.tobytes())
            self.assertNotEqual(f1.tobytes(), f3.tobytes())

            # Empty metrics do not crash any preset
            empty = SystemMetrics()
            self.assertEqual(r2.render(empty, now=fixed_now).size, (480, 480))
            self.assertEqual(r3.render(empty, now=fixed_now).size, (480, 480))

    def test_diy_renderer_supports_all_elements_and_persistence(self):
        metrics = self._sample_metrics()
        history = self._sample_history()
        fixed_now = datetime(2026, 12, 26, 20, 35, 12)

        with tempfile.TemporaryDirectory() as tmp:
            layouts_dir = Path(tmp) / "layouts"
            custom = make_template_layout("starter")
            custom["id"] = "my-custom-test"
            custom["name"] = "测试 DIY 布局"
            custom["elements"].extend([
                {"id": "arc1", "type": "arc", "x": 240, "y": 240, "source": "gpu_load", "radius": 200, "thickness": 12, "show_value": True},
                {"id": "sp1", "type": "sparkline", "x": 240, "y": 310, "source": "cpu_load", "width": 200, "height": 60},
                {"id": "clk1", "type": "clock", "style": "analog", "x": 120, "y": 140, "radius": 38, "show_seconds": True},
                {"id": "clk2", "type": "clock", "style": "digital", "x": 350, "y": 140, "font_size": 22},
            ])

            saved = save_layout(custom, layouts_dir)
            self.assertEqual(saved["id"], "my-custom-test")
            self.assertEqual(len(list_layouts(layouts_dir)), 1)
            loaded = load_layout("my-custom-test", layouts_dir)
            self.assertIsNotNone(loaded)
            self.assertEqual(loaded["name"], "测试 DIY 布局")

            renderer = CustomLayoutRenderer(loaded)
            img = renderer.render(metrics, history=history, now=fixed_now)
            self.assertEqual(img.size, (480, 480))
            self.assertEqual(img.mode, "RGB")
            self.assertIsInstance(renderer.frame_key(metrics, fixed_now), tuple)

            self.assertTrue(delete_layout("my-custom-test", layouts_dir))
            self.assertEqual(list_layouts(layouts_dir), [])

    def test_full_frame_style_loop_reloads_on_config_change(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg = Path(tmp) / "config.json"
            save_config({"style": "dual_arc_cockpit"}, cfg)
            watcher = app._ConfigWatcher(cfg)

            screen = MagicMock()
            sampler = MagicMock()
            sampler.sample.return_value = self._sample_metrics()
            sampler.history = self._sample_history()
            renderer = DualArcCockpitStyle()

            calls = [0]

            def fake_sleep(_sec):
                calls[0] += 1
                if calls[0] == 1:
                    # Simulate external config modification from web manager
                    save_config({"style": "cyber_hud_grid"}, cfg)
                    # Advance watcher check window
                    watcher._last_check = -10.0

            with patch("sama_lcd.app.time.sleep", side_effect=fake_sleep):
                with self.assertRaises(app._ConfigReload):
                    app._run_full_frame_style(
                        screen,
                        renderer,
                        sampler,
                        style_name="dual_arc_cockpit",
                        sample_interval=0.5,
                        watcher=watcher,
                    )
            self.assertGreaterEqual(screen.show.call_count, 1)

    def test_web_manager_http_endpoints(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            cfg_path = root / "config.json"
            layouts_dir = root / "layouts"
            uploads_dir = root / "uploads"
            save_config({"style": "dual_arc_cockpit", "brightness": 80}, cfg_path)

            broker = LiveMetricsBroker(interval=5.0)
            server = ManagerServer(
                ("127.0.0.1", 0),
                config_path=cfg_path,
                layouts_dir=layouts_dir,
                uploads_dir=uploads_dir,
                project_root=root,
                broker=broker,
            )
            port = server.server_address[1]
            t = threading.Thread(target=server.serve_forever, daemon=True)
            t.start()
            base = f"http://127.0.0.1:{port}"
            try:
                # 1. GET /api/state
                with urlopen(f"{base}/api/state", timeout=5) as r:
                    state = json.loads(r.read().decode("utf-8"))
                self.assertEqual(state["config"]["style"], "dual_arc_cockpit")
                self.assertEqual(len(state["presets"]), 3)

                # 2. POST /api/config updates refresh interval and style
                req = Request(
                    f"{base}/api/config",
                    data=json.dumps({"sample_interval": 0.5, "fps": 12, "style": "cyber_hud_grid"}).encode("utf-8"),
                    headers={"Content-Type": "application/json"},
                    method="POST",
                )
                with urlopen(req, timeout=5) as r:
                    res = json.loads(r.read().decode("utf-8"))
                self.assertTrue(res["ok"])
                self.assertEqual(res["config"]["sample_interval"], 0.5)
                self.assertEqual(res["config"]["style"], "cyber_hud_grid")

                # 3. GET preset PNG preview
                with urlopen(f"{base}/api/preview/preset/dual_arc_cockpit.png?simulate=1", timeout=5) as r:
                    png = r.read()
                with Image.open(io.BytesIO(png)) as img:
                    self.assertEqual(img.size, (480, 480))

                # 4. POST /api/layouts & /api/preview/custom
                tpl = make_template_layout("cyber_hud_grid")
                tpl["id"] = "api-diy-1"
                tpl["name"] = "API DIY 测试"
                req = Request(
                    f"{base}/api/layouts",
                    data=json.dumps({"layout": tpl, "apply": True}).encode("utf-8"),
                    headers={"Content-Type": "application/json"},
                    method="POST",
                )
                with urlopen(req, timeout=5) as r:
                    saved = json.loads(r.read().decode("utf-8"))
                self.assertEqual(saved["layout"]["id"], "api-diy-1")
                self.assertEqual(saved["config"]["style"], "custom")
                self.assertEqual(saved["config"]["custom_layout"], "api-diy-1")

                req = Request(
                    f"{base}/api/preview/custom",
                    data=json.dumps({"layout": tpl, "metrics": {"cpu_temp": 75, "cpu_load": 88}}).encode("utf-8"),
                    headers={"Content-Type": "application/json"},
                    method="POST",
                )
                with urlopen(req, timeout=5) as r:
                    custom_png = r.read()
                with Image.open(io.BytesIO(custom_png)) as img:
                    self.assertEqual(img.size, (480, 480))

                # 5. POST /api/assets/upload
                buf = io.BytesIO()
                Image.new("RGBA", (64, 64), (100, 200, 150, 255)).save(buf, format="PNG")
                b64 = base64.b64encode(buf.getvalue()).decode("ascii")
                req = Request(
                    f"{base}/api/assets/upload",
                    data=json.dumps({"filename": "badge.png", "data_base64": f"data:image/png;base64,{b64}"}).encode("utf-8"),
                    headers={"Content-Type": "application/json"},
                    method="POST",
                )
                with urlopen(req, timeout=5) as r:
                    up = json.loads(r.read().decode("utf-8"))
                self.assertTrue(up["ok"])
                self.assertTrue((root / up["asset"]["path"]).exists())

                # 6. Static UI index.html served
                with urlopen(f"{base}/", timeout=5) as r:
                    html = r.read().decode("utf-8")
                self.assertIn("SAMA XW360W", html)
            finally:
                server.shutdown()
                server.server_close()

    def test_tray_icon_and_dbus_xml(self):
        self.assertIn("org.kde.StatusNotifierItem", SNI_INTROSPECTION_XML)
        self.assertIn("com.canonical.dbusmenu", DBUSMENU_INTROSPECTION_XML)
        for status in ("active", "stopped", "failed"):
            pixmaps = build_icon_pixmaps(status)
            self.assertEqual(len(pixmaps), 2)
            self.assertEqual(len(pixmaps[0][2]), 32 * 32 * 4)
            self.assertEqual(len(pixmaps[1][2]), 64 * 64 * 4)


if __name__ == "__main__":
    unittest.main()
