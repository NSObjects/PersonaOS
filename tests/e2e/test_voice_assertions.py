import unittest

from voice_live import mentions_fixture_badge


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


if __name__ == "__main__":
    unittest.main()
