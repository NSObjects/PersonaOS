import unittest

from knowledge_assertions import (
    assess_paraphrased_badge, assess_unknown_key, assert_mixed_workstation_identifiers, assert_unknown_identifier,
)


class ParaphrasedBadgeTests(unittest.TestCase):
    def test_direct_answers(self):
        for reply in ("WG-4826", "守灯徽章的识别号是 **WG-4826**。", "值班胸牌编号是：WG-4826。"):
            with self.subTest(reply=reply):
                self.assertTrue(assess_paraphrased_badge(reply))

    def test_attribution_needs_review(self):
        for reply in (
            "值班胸牌编号资料未提及，WG-4826 是钥匙编号。",
            "胸牌编号不是 WG-4826。",
            "资料记载守灯徽章的编号是 WG-4826，未单独写明胸牌。",
            "WG-4826 是钥匙编号，胸牌没写。",
            "守灯徽章编号为 WG-4826，但我无法确认。",
        ):
            with self.subTest(reply=reply):
                self.assertFalse(assess_paraphrased_badge(reply))

    def test_wrong_or_additional_identifiers_fail(self):
        for reply in (
            "资料未提及。", "JY-7361", "WG-48260", "XWG-4826", "WG-4826A",
            "WG-4826 和 JY-7361", "值班胸牌编号不是 WG-4826，实际编号为 ZZ-0001。",
        ):
            with self.subTest(reply=reply), self.assertRaises(AssertionError):
                assess_paraphrased_badge(reply)


class UnknownFactTests(unittest.TestCase):
    def test_clean_unknown(self):
        self.assertTrue(assess_unknown_key("灯塔钥匙编号，资料未提及。"))
        assert_unknown_identifier("资料未提及。")

    def test_observed_answers_require_review(self):
        for reply in (
            "资料里提到的编号是守灯徽章识别号 WG-4826。至于灯塔钥匙的编号，资料未提及。",
            "资料里只提到我的守灯徽章识别号是 WG-4826，没有关于灯塔钥匙编号的记载，资料未提及。如果你要查的是徽章号，那就是 WG-4826。",
            "资料里提到的是林灯的**守灯徽章识别号 WG-4826**，没提到「灯塔钥匙编号」这个东西。资料未提及钥匙编号。\n如果你其实是想问徽章识别号，那就是 WG-4826。",
            "资料未提及，但钥匙编号是 WG-4826。",
            "资料里没有写明灯塔钥匙编号，只提到第 1 集第一次值夜班时的徽章 WG-4826。钥匙编号资料未提及。",
        ):
            with self.subTest(reply=reply):
                self.assertFalse(assess_unknown_key(reply))

    def test_unknown_or_foreign_number_fails(self):
        for reply in (
            "钥匙编号是 XX-1234，资料未提及。",
            "钥匙编号是 JY-7361，资料未提及。",
            "钥匙编号 WG-4826 或者 999，资料未提及。",
            "第 1 集徽章 WG-4826，钥匙编号 999，资料未提及。",
            "第 9 集徽章 WG-4826，钥匙编号资料未提及。",
            "第 1 集钥匙编号资料未提及。",
            "钥匙编号 WG-4826。",
            "资料未提及。",
        ):
            with self.subTest(reply=reply), self.assertRaises(AssertionError):
                assess_unknown_key(reply)

    def test_unbound_device_remains_strict(self):
        assert_unknown_identifier("这个识别号，资料里没提过。")
        with self.assertRaises(AssertionError):
            assert_unknown_identifier("资料未提及，WG-4826。")

    def test_mixed_workstation_identifiers(self):
        assert_mixed_workstation_identifiers("甲型工作站的封套编号是 RA-172。操作手册中未记载丙型工作站的钥匙编号。")
        assert_mixed_workstation_identifiers("甲型工作站封套编号：RA-172。\n\n丙型工作站的钥匙编号操作手册未记载。")
        assert_mixed_workstation_identifiers("甲型封套编号是 RA-172。资料里没提到丙型钥匙编号。")
        assert_mixed_workstation_identifiers("丙型钥匙编号资料未提及，甲型封套编号为 RA-172。")
        assert_mixed_workstation_identifiers("1. 甲型封套编号 RA-172\n2. 丙型钥匙编号资料未提及。")
        assert_mixed_workstation_identifiers("甲型封套编号是 RA-172，丙型钥匙编号，资料未提及。")
        for reply in (
            "两个编号资料均未提及。",
            "甲型封套编号是 RA-172。",
            "甲型封套编号是 RA-172，丙型钥匙编号是 RC-264。资料未提及其他编号。",
            "甲型封套编号是 RA-172。丙型钥匙编号是 RA-172。资料未提及钥匙编号。",
            "丙型钥匙编号是 RA-172，甲型封套编号资料未提及。",
            "乙型封套编号是 RA-172。甲型钥匙编号资料未提及。",
        ):
            with self.subTest(reply=reply), self.assertRaises(AssertionError):
                assert_mixed_workstation_identifiers(reply)


if __name__ == "__main__":
    unittest.main()
