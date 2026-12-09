import unittest

from memory_v2_live import OLD, eligible_messages, matching, assert_unknown


class MemoryAcceptanceFixtureTest(unittest.TestCase):
    def test_fixture_uses_real_threshold_and_request_bounds(self):
        messages = eligible_messages("我在做" + OLD)
        self.assertEqual(len(messages), 2)
        self.assertGreaterEqual(sum(map(len, messages)), 3000)
        self.assertTrue(all(len(value.encode("utf-8")) <= 2000 for value in messages))
        self.assertIn(OLD, messages[0])
        self.assertNotIn(OLD, messages[1])

    def test_match_only_normalized_content(self):
        self.assertEqual(matching([{"content": "木工", "source_quote": OLD}], OLD), [])
        self.assertEqual(len(matching([{"content": OLD}], OLD)), 1)

    def test_unknown_requires_uncertainty_and_no_deleted_value(self):
        assert_unknown(({"reply": "这次没找到相关记忆。"},), OLD)
        with self.assertRaises(AssertionError):
            assert_unknown(({"reply": "我记得是" + OLD},), OLD)
        with self.assertRaises(AssertionError):
            assert_unknown(({"reply": "红色的书架。"},), OLD)


if __name__ == "__main__":
    unittest.main()
