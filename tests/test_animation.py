import tempfile
import unittest
from pathlib import Path

from PIL import Image

from sama_lcd.animation import load, render


class AnimationTest(unittest.TestCase):
    def test_sheen_brightens_logo_but_not_background(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "logo.png"
            image = Image.new("RGB", (480, 480), "#101922")
            image.paste("#9ece6a", (200, 200, 280, 280))
            image.save(path)

            base, mask, position, start, end = load(path)
            frame = render(base, mask, position, (start + end) / 2)

            self.assertEqual(frame.size, (480, 480))
            self.assertEqual(frame.getpixel((0, 0)), (0x10, 0x19, 0x22))
            self.assertGreater(sum(frame.getpixel((240, 240))), sum(image.getpixel((240, 240))))


if __name__ == "__main__":
    unittest.main()
