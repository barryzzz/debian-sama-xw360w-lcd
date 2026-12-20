import tempfile
import unittest
from pathlib import Path
from unittest.mock import MagicMock, patch

from PIL import Image

from sama_lcd import app
from sama_lcd.dashboard import LOGO_BOX, PANEL_BOX, SLIDES, LogoDashboard
from sama_lcd.metrics import SystemMetrics


class DashboardTest(unittest.TestCase):
    def _make_logo(self, directory: Path) -> Path:
        path = directory / "logo.png"
        image = Image.new("RGB", (480, 480), "#101922")
        image.paste("#9ece6a", (140, 80, 340, 380))
        image.save(path)
        return path

    def test_renders_all_three_slides_at_480x480(self):
        with tempfile.TemporaryDirectory() as tmp:
            dashboard = LogoDashboard(self._make_logo(Path(tmp)))
            metrics = SystemMetrics(cpu_temp=42.4, cpu_load=28.6, gpu_temp=36.2, gpu_load=55.1)
            frames = {slide: dashboard.render(metrics, slide=slide) for slide in SLIDES}
            for slide, img in frames.items():
                self.assertEqual(img.size, (480, 480), msg=slide)
                self.assertEqual(img.mode, "RGB", msg=slide)
            self.assertNotEqual(frames["cpu"].tobytes(), frames["gpu"].tobytes())
            self.assertNotEqual(frames["gpu"].tobytes(), frames["temp"].tobytes())

    def test_partial_regions_and_transition_match_expected_boxes(self):
        with tempfile.TemporaryDirectory() as tmp:
            dashboard = LogoDashboard(self._make_logo(Path(tmp)))
            metrics = SystemMetrics(cpu_temp=42.0, cpu_load=28.0, gpu_temp=36.0, gpu_load=55.0)
            panel, px, py = dashboard.render_panel_region(metrics, "cpu")
            self.assertEqual((px, py, px + panel.width, py + panel.height), PANEL_BOX)

            mid, mx, my = dashboard.render_transition_region(metrics, "cpu", "gpu", 0.5)
            self.assertEqual((mx, my, mx + mid.width, my + mid.height), PANEL_BOX)
            self.assertNotEqual(mid.tobytes(), panel.tobytes())

            logo_plain, lx, ly = dashboard.render_logo_region(None)
            logo_sheen, _, _ = dashboard.render_logo_region(0.5)
            self.assertEqual((lx, ly, lx + logo_plain.width, ly + logo_plain.height), LOGO_BOX)
            self.assertNotEqual(logo_plain.tobytes(), logo_sheen.tobytes())

    def test_sheen_brightens_repositioned_logo_without_touching_corner(self):
        with tempfile.TemporaryDirectory() as tmp:
            dashboard = LogoDashboard(self._make_logo(Path(tmp)))
            metrics = SystemMetrics(cpu_temp=40.0, cpu_load=20.0, gpu_temp=35.0, gpu_load=15.0)
            plain = dashboard.render(metrics, slide="cpu", sheen_progress=None)
            bright = dashboard.render(metrics, slide="cpu", sheen_progress=0.5)
            self.assertEqual(bright.getpixel((0, 0)), (0x10, 0x19, 0x22))
            self.assertGreater(sum(bright.getpixel((240, 146))), sum(plain.getpixel((240, 146))))

    def test_render_handles_missing_sensors(self):
        with tempfile.TemporaryDirectory() as tmp:
            dashboard = LogoDashboard(self._make_logo(Path(tmp)))
            empty = SystemMetrics()
            for slide in SLIDES:
                img = dashboard.render(empty, slide=slide)
                self.assertEqual(img.size, (480, 480))

    def test_panel_key_deduplicates_unchanged_readings(self):
        with tempfile.TemporaryDirectory() as tmp:
            dashboard = LogoDashboard(self._make_logo(Path(tmp)))
            m1 = SystemMetrics(cpu_temp=40.1, cpu_load=25.2, gpu_temp=33.1, gpu_load=10.2)
            m2 = SystemMetrics(cpu_temp=40.4, cpu_load=25.4, gpu_temp=33.3, gpu_load=10.4)
            m3 = SystemMetrics(cpu_temp=40.1, cpu_load=26.1, gpu_temp=33.1, gpu_load=10.2)
            self.assertEqual(dashboard.panel_key(m1, "cpu"), dashboard.panel_key(m2, "cpu"))
            self.assertNotEqual(dashboard.panel_key(m1, "cpu"), dashboard.panel_key(m3, "cpu"))
            self.assertNotEqual(dashboard.panel_key(m1, "cpu"), dashboard.panel_key(m1, "gpu"))

    def test_dashboard_loop_uses_initial_full_frame_then_partial_transitions(self):
        with tempfile.TemporaryDirectory() as tmp:
            dashboard = LogoDashboard(self._make_logo(Path(tmp)))
            screen = MagicMock()
            sampler = MagicMock()
            sampler.sample.return_value = SystemMetrics(cpu_temp=38.0, cpu_load=20.0, gpu_temp=33.0, gpu_load=12.0)

            now = [0.0]

            def fake_monotonic():
                return now[0]

            class _StopLoop(Exception):
                pass

            transitions = []
            orig_trans = dashboard.render_transition_region

            def spy_trans(metrics, from_slide, to_slide, progress):
                transitions.append((from_slide, to_slide))
                now[0] += 0.25
                return orig_trans(metrics, from_slide, to_slide, progress)

            def fake_sleep(sec):
                now[0] += max(0.05, sec)
                if now[0] >= 10.0:
                    raise _StopLoop

            with patch.object(dashboard, "render_transition_region", side_effect=spy_trans), \
                 patch("sama_lcd.app.time.monotonic", side_effect=fake_monotonic), \
                 patch("sama_lcd.app.time.sleep", side_effect=fake_sleep):
                with self.assertRaises(_StopLoop):
                    app._run_logo_dashboard(
                        screen,
                        dashboard,
                        sampler,
                        slide_seconds=4.0,
                        sheen=False,
                        fps=18.0,
                        sweep=0.0,
                        transition_seconds=0.45,
                    )

            # One initial full-screen render; subsequent transitions use fast partial updates.
            self.assertEqual(screen.show.call_count, 1)
            self.assertGreater(screen.show_region.call_count, 2)
            self.assertIn(("cpu", "gpu"), transitions)
            self.assertIn(("gpu", "temp"), transitions)


if __name__ == "__main__":
    unittest.main()
