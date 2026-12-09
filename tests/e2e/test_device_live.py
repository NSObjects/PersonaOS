"""Offline device acceptance harness regressions; no credentials or cloud calls."""

import json
import unittest
from unittest.mock import Mock, patch

import device_live as live


class DeviceAudioContractTest(unittest.TestCase):
    def test_hello_requires_current_downlink_frame(self):
        device = {"token": "fixture", "device": {"mac": "02:00:00:00:00:42"}}
        for duration in (60, 20):
            with self.subTest(duration=duration):
                ws = Mock()
                ws.recv.return_value = json.dumps({
                    "type": "hello", "session_id": "fixture-session",
                    "audio_params": {"format": "opus", "sample_rate": 24000,
                                     "channels": 1, "frame_duration": duration},
                })
                with patch.object(live.websocket, "create_connection", return_value=ws):
                    if duration == 60:
                        self.assertEqual(live.open_device(device), (ws, "fixture-session"))
                        self.assertEqual(json.loads(ws.send.call_args.args[0])["audio_params"], {
                            "format": "opus", "sample_rate": 16000, "channels": 1,
                            "frame_duration": 60,
                        })
                        ws.close.assert_not_called()
                    else:
                        with self.assertRaisesRegex(AssertionError, "unexpected device audio parameters"):
                            live.open_device(device)
                        ws.close.assert_called_once()

    def test_native_opus_decoder_checks_frame_duration(self):
        codec = live.Opus()
        packets = list(codec.capture([0] * 960))
        self.assertGreater(len(packets), 0)
        self.assertEqual(len(codec.decode(packets, 24000)), len(packets) * 1440)
        # Encode genuine 20ms packets: the old downlink format must fail.
        with patch.object(live, "FRAME", 320):
            old_packets = list(codec.capture([0] * 320))
        self.assertGreater(len(old_packets), 0)
        with self.assertRaisesRegex(AssertionError, "unexpected device downlink samples 480"):
            codec.decode(old_packets, 24000)


if __name__ == "__main__":
    unittest.main()
