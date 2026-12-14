import unittest
from unittest.mock import patch

from voice_live import wait_for_mysql

from memory_v2_live import OLD, eligible_messages, matching, assert_unknown


class MemoryAcceptanceFixtureTest(unittest.TestCase):
    def test_fixture_uses_real_threshold_and_request_bounds(self):
        messages = eligible_messages("我在做" + OLD)
        self.assertEqual(len(messages), 2)
        self.assertGreaterEqual(sum(map(len, messages)), 3000)
        self.assertTrue(all(len(value.encode("utf-8")) <= 2000 for value in messages))
        self.assertIn(OLD, messages[0])
        self.assertNotIn(OLD, messages[1])

    @patch.dict("os.environ", {"PERSONAOS_CI_MYSQL_CONTAINER": "fixture"})
    def test_archive_barrier_polls_only_read_query(self):
        with patch("voice_live.subprocess.check_output", side_effect=[b"0", b"1"]) as sql, \
                patch("voice_live.time.sleep") as pause:
            wait_for_mysql("SELECT 1", "missing archive")
        self.assertEqual(sql.call_count, 2)
        self.assertTrue(all(call.args[0][-1] == "SELECT 1" for call in sql.call_args_list))
        pause.assert_called_once()

    @patch.dict("os.environ", {"PERSONAOS_CI_MYSQL_CONTAINER": "fixture"})
    def test_archive_timeout_fails_acceptance(self):
        with patch("voice_live.time.monotonic", side_effect=[0, 61]):
            with self.assertRaisesRegex(AssertionError, "missing archive"):
                wait_for_mysql("SELECT 0", "missing archive")

    def test_match_only_normalized_content(self):
        self.assertEqual(matching([{"content": "木工", "source_quote": OLD}], OLD), [])
        self.assertEqual(len(matching([{"content": OLD}], OLD)), 1)

    def test_unknown_requires_uncertainty_and_no_deleted_value(self):
        assert_unknown(({"reply": "这次没找到相关记忆。"},), OLD)
        assert_unknown(({"reply": "资料里没提你的称呼，我就不乱猜了。"},), "苔原旅人")
        assert_unknown(({"reply": "资料没提过你的名字。"},), "苔原旅人")
        with self.assertRaises(AssertionError):
            assert_unknown(({"reply": "我记得是" + OLD},), OLD)
        with self.assertRaises(AssertionError):
            assert_unknown(({"reply": "红色的书架。"},), OLD)


if __name__ == "__main__":
    unittest.main()
