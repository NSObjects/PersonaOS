import unittest
from unittest.mock import patch

from voice_live import api, mentions_fixture_badge


class VoiceBadgeTests(unittest.TestCase):
    def test_correct_spoken_and_written_badge(self):
        for text in (
            "HT-8396", "H T 杠 8396", "H T 横杠 八三九六",
            "ＨＴ－８３９６", "ht8396", "H T 连字符 八 三 九 六",
            "H T — 8 3 9 6",
        ):
            with self.subTest(text=text):
                self.assertTrue(mentions_fixture_badge(text))

    def test_wrong_or_incomplete_badge(self):
        for text in (
            "HT-8397", "XT-8396", "XHT-8396", "HT-83960",
            "HT-8396A", "HT-18396", "H T 杠 8397", "8396",
            "HT-839", "H T 错误 8396",
        ):
            with self.subTest(text=text):
                self.assertFalse(mentions_fixture_badge(text))


class APIEnvelopeTests(unittest.TestCase):
    def test_successful_command_can_omit_data(self):
        with patch("voice_live.request", return_value=(b'{"code":100001}', "application/json", 12)):
            self.assertEqual(api("POST", "/api/test-command", {}), (None, 12))

    def test_query_preserves_payload(self):
        with patch("voice_live.request", return_value=(b'{"code":100001,"data":{"ok":true}}', "application/json", 12)):
            self.assertEqual(api("GET", "/api/test-query"), ({"ok": True}, 12))

    def test_unsuccessful_envelope_is_rejected(self):
        with patch("voice_live.request", return_value=(b'{"code":100002}', "application/json", 12)):
            with self.assertRaises(AssertionError):
                api("POST", "/api/test-command", {})


if __name__ == "__main__":
    unittest.main()
