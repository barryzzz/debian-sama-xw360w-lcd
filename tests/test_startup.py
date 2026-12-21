import unittest
from pathlib import Path
from unittest.mock import Mock, patch

from sama_lcd import app
from sama_lcd.discovery import Device, DeviceUnavailable
from sama_lcd.transport import (
    DEFAULT_BRIGHTNESS,
    ORIENTATIONS,
    NoHelloResponse,
    ProtocolMismatch,
    ScreenSession,
    probe_serial,
    wake_if_sleeping,
)


class StartupTest(unittest.TestCase):
    @patch("sama_lcd.transport.inspect")
    def test_empty_hello_is_distinct_from_invalid_reply(self, _inspect):
        port = Mock()
        port.write.return_value = 250
        port.read.return_value = b""
        with self.assertRaises(NoHelloResponse):
            probe_serial(port)
        port.read.return_value = b"unexpected"
        with self.assertRaises(ProtocolMismatch) as error:
            probe_serial(port)
        self.assertNotIsInstance(error.exception, NoHelloResponse)

    @patch("sama_lcd.app.time.sleep")
    @patch("sama_lcd.app.ScreenSession")
    def test_startup_retries_only_empty_hello(self, session, sleep):
        session.return_value.__enter__.side_effect = [
            NoHelloResponse("empty"),
            ProtocolMismatch("invalid reply"),
        ]
        with self.assertRaisesRegex(ProtocolMismatch, "invalid reply"):
            app.run()
        self.assertEqual(session.call_count, 2)
        sleep.assert_called_once_with(2)

    @patch("sama_lcd.app.time.sleep")
    @patch("sama_lcd.app.ScreenSession")
    def test_repeated_empty_hello_stops_after_limit(self, session, sleep):
        session.return_value.__enter__.side_effect = NoHelloResponse("empty")
        with self.assertRaisesRegex(ProtocolMismatch, "连续 10 次"):
            app.run()
        self.assertEqual(session.call_count, app.HELLO_ATTEMPTS)
        self.assertEqual(sleep.call_count, app.HELLO_ATTEMPTS - 1)

    @patch("sama_lcd.transport.time.sleep")
    @patch("sama_lcd.transport.serial.Serial")
    @patch("sama_lcd.transport.inspect_wake")
    @patch("sama_lcd.transport.inspect")
    def test_wake_if_sleeping_pokes_ct21inch_until_display_returns(self, mock_inspect, mock_wake, mock_serial, _sleep):
        awake = Device(Path("/dev/serial/by-id/a"), Path("/dev/ttyACM0"), Path("/sys/usb"), True, True)
        wake = Device(Path("/dev/serial/by-id/w"), Path("/dev/ttyACM1"), Path("/sys/usb2"), True, True)
        mock_inspect.side_effect = [DeviceUnavailable("sleeping"), awake]
        mock_wake.return_value = wake
        mock_serial.return_value.__enter__.return_value = Mock()

        self.assertTrue(wake_if_sleeping(attempts=2))
        mock_serial.assert_called_once_with(str(wake.link), 115200, timeout=1, write_timeout=1, rtscts=True)

    @patch("sama_lcd.transport.probe_serial", return_value=("chs_5inch.dev1_rom1.88", 88))
    @patch("sama_lcd.transport.GuardedRevC")
    def test_screen_session_turns_on_backlight_during_init(self, mock_lcd_cls, _probe):
        calls = []
        lcd = mock_lcd_cls.return_value
        lcd.ScreenOn.side_effect = lambda: calls.append(("ScreenOn",))
        lcd.SetBrightness.side_effect = lambda level: calls.append(("SetBrightness", level))
        lcd.SetOrientation.side_effect = lambda orient: calls.append(("SetOrientation", orient))

        with ScreenSession(ORIENTATIONS["portrait"], brightness=90) as session:
            self.assertEqual(session.brightness, 90)
        self.assertEqual(
            calls,
            [
                ("ScreenOn",),
                ("SetBrightness", 90),
                ("SetOrientation", ORIENTATIONS["portrait"]),
            ],
        )

    @patch("sama_lcd.transport.probe_serial", return_value=("chs_5inch.dev1_rom1.88", 88))
    @patch("sama_lcd.transport.GuardedRevC")
    def test_screen_session_uses_default_brightness_and_clamps(self, mock_lcd_cls, _probe):
        with ScreenSession() as session:
            self.assertEqual(session.brightness, DEFAULT_BRIGHTNESS)
        mock_lcd_cls.return_value.SetBrightness.assert_called_with(DEFAULT_BRIGHTNESS)

        with ScreenSession(brightness=150) as session:
            self.assertEqual(session.brightness, 100)
        mock_lcd_cls.return_value.SetBrightness.assert_called_with(100)


if __name__ == "__main__":
    unittest.main()
