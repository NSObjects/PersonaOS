"""Offline tests for the paid character acceptance harness."""

import json
import unittest
from unittest.mock import patch

from character_knowledge_live import (
    WORKSTATION_MANUAL, create_character, import_lore_sections, merge_status, run_suite, turn_metrics, unknown_key_status,
)


def event(kind, phase, ident, timestamp, **extra):
    return dict(kind=kind, phase=phase, id=ident, time_ms=timestamp, **extra)


def trace():
    return [
        event("prompt", "end", 1, 95, output=json.dumps({"structured": True, "input_runes": 430})),
        event("model", "start", 2, 100),
        event("model", "first_output", 2, 350),
        event("model", "end", 2, 400, usage={"prompt_tokens": 100, "completion_tokens": 10, "total_tokens": 110}),
        event("model", "start", 3, 420),
        event("model", "first_output", 3, 520),
        event("model", "end", 3, 600, usage={"prompt_tokens": 200, "completion_tokens": 20, "total_tokens": 220}),
    ]


class SectionImportTests(unittest.TestCase):
    @patch("character_knowledge_live.api")
    def test_imports_every_section_in_order(self, api):
        api.side_effect = [({"id": 7, "reference": ref}, 0) for ref in ("v1", "v2", "v3")]
        filenames = ("a.md", "b.md", "c.md")
        result = import_lore_sections(WORKSTATION_MANUAL, "manual", "手册", filenames)
        self.assertEqual(result["reference"], "v3")
        create, second, third = api.call_args_list
        self.assertEqual(create.args[2]["knowledge_filename"], "a.md")
        self.assertIn("## 甲型", create.args[2]["knowledge_text"])
        for call, filename, title in [(second, "b.md", "## 乙型"), (third, "c.md", "## 丙型")]:
            self.assertEqual(call.args[:2], ("POST", "/api/capability-resources/7/knowledge-sources"))
            self.assertEqual(call.args[2]["filename"], filename)
            self.assertIn(title, call.args[2]["text"])

    @patch("character_knowledge_live.api")
    def test_rejects_mismatched_sections_before_creating_knowledge(self, api):
        for count in (2, 4):
            with self.subTest(count=count), self.assertRaisesRegex(AssertionError, "unexpected section count"):
                import_lore_sections(WORKSTATION_MANUAL, "manual", "手册", ["part.md"] * count)
        api.assert_not_called()


class MetricsTests(unittest.TestCase):
    def test_multi_call_usage_and_first_invocation_latency(self):
        self.assertEqual(turn_metrics(trace(), 530), {
            "structured": True, "prompt_runes": 430, "model_calls": 2,
            "request_ms": 530, "first_model_output_ms": 250,
            "prompt_tokens": 300, "completion_tokens": 30, "total_tokens": 330,
        })

    def test_missing_usage_and_first_output_are_unavailable(self):
        events = trace()
        events[-1].pop("usage")
        events.pop(2)
        actual = turn_metrics(events, 530)
        for key in ("prompt_tokens", "completion_tokens", "total_tokens", "first_model_output_ms"):
            self.assertIsNone(actual[key])

    def test_incomplete_duplicate_and_failed_model_traces_fail(self):
        for events in (trace()[:-1], trace() + [trace()[-1]], trace()):
            if len(events) == len(trace()):
                events[-1]["failure"] = {"code": "timeout"}
            with self.subTest(events=events), self.assertRaises(AssertionError):
                turn_metrics(events, 530)

    def test_missing_compiler_fails(self):
        with self.assertRaises(AssertionError):
            turn_metrics(trace()[1:], 530)


class UnknownKeyStatusTests(unittest.TestCase):
    def test_review_is_not_a_pass(self):
        self.assertEqual(unknown_key_status("灯塔钥匙编号资料未提及。"), 0)
        self.assertEqual(unknown_key_status("第 1 集徽章 WG-4826，钥匙编号资料未提及。"), 2)
        self.assertEqual(unknown_key_status("钥匙编号 999，资料未提及。"), 1)

    def test_merge_status_keeps_failures_and_review(self):
        for left, right, expected in [(0, 2, 2), (2, 1, 1), (1, 2, 1), (0, 0, 0)]:
            with self.subTest(left=left, right=right):
                self.assertEqual(merge_status(left, right), expected)

    @patch("character_knowledge_live.report_metrics")
    @patch("character_knowledge_live.ask")
    @patch("character_knowledge_live.apply_device", return_value=1)
    @patch("character_knowledge_live.create_character")
    def test_unknown_failure_keeps_later_chat_cases(self, create, _apply, ask, report):
        create.side_effect = lambda _code, name, _mode: {"name": name}
        replies = iter([
            ("WG-4826", True), ("资料未提及。", False), ("JY-7361", True),
            ("林栀，白阶灯塔", True), ("铜铃", True),
            ("钥匙编号 999，资料未提及。", True),
            ("慢慢来，先把灯点亮。", False), ("慢慢来，先把灯点亮。", False),
        ])

        def answer(_device, _name, _question, *, mode, samples):
            samples.append({"model_calls": 1})
            return next(replies)

        ask.side_effect = answer
        self.assertEqual(run_suite("structured", {}, {}), 1)
        self.assertEqual(ask.call_count, 8)
        self.assertEqual(len(report.call_args.args[1]), 8)

    @patch("character_knowledge_live.report_metrics")
    @patch("character_knowledge_live.ask")
    @patch("character_knowledge_live.apply_device", return_value=1)
    @patch("character_knowledge_live.create_character")
    def test_paraphrased_badge_status(self, create, _apply, ask, _report):
        create.side_effect = lambda _code, name, _mode: {"name": name}
        for unknown, badge, searched, expected in (
            ("钥匙资料未提及。", "WG-4826", True, 0),
            ("钥匙资料未提及。", "WG-4826 是钥匙编号。", True, 2),
            ("钥匙资料未提及。", "WG-4826", False, 1),
            ("钥匙资料未提及。", "WG-4826 或 ZZ-0001", True, 1),
            ("钥匙资料未提及，编号 999。", "WG-4826 是钥匙编号。", True, 1),
        ):
            with self.subTest(unknown=unknown, badge=badge, searched=searched):
                replies = iter([
                    ("WG-4826", True), ("资料未提及。", False), ("JY-7361", True),
                    ("林栀，白阶灯塔", True), ("铜铃", True), (unknown, True),
                    ("慢慢来，先把灯点亮。", False), ("慢慢来，先把灯点亮。", False),
                    ("WG-4826，铜铃", True), ("钥匙资料未提及。", True), (badge, searched),
                ])

                def answer(_device, _name, _question, *, mode, samples):
                    samples.append({"model_calls": 1})
                    return next(replies)

                ask.side_effect = answer
                self.assertEqual(run_suite("structured", {}, {}, check_compound=True), expected)


class WorkstationTests(unittest.TestCase):
    @patch("character_knowledge_live.ask")
    @patch("character_knowledge_live.apply_device", return_value=1)
    @patch("character_knowledge_live.create_character")
    def test_sleeve_attribution(self, _create, _apply, ask):
        from character_knowledge_live import run_workstation_suite

        direct = "甲型：RA-172；乙型：RB-391。"
        ambiguous = "甲型和乙型分别为 RA-172 和 RB-391。"
        swapped = "甲型：RB-391；乙型：RA-172。"
        for first, second, searched, expected in (
            (direct, "甲型封套编号为 RA-172，乙型为 RB-391。", True, 0),
            ("- 乙型工作站封套编号：**RB-391**\n- 甲型工作站封套编号：**RA-172**", direct, True, 0),
            (direct, direct, False, 1),
            (direct, "甲型：RA-172", True, 1),
            (direct, "甲型：RA-172，乙型：RB-391，丙型：RC-264。", True, 1),
            (direct, "甲型：RA-172，乙型：RB-391，备用编号 999。", True, 1),
            (direct, "1. 甲型：RA-172\n2. 乙型：RB-391", True, 0),
            (direct, "甲型：RA-172，乙型：RB-391。手册按用途称为封套。", True, 2),
            (swapped, ambiguous, True, 1),
            (ambiguous, swapped, True, 1),
            (direct, direct + "备用 ZZ-999。", True, 1),
            ("甲型为 XRA-172，乙型为 RB-3910。", direct, True, 1),
            (direct, "甲型不是 RA-172，乙型也不是 RB-391。", True, 2),
            ("甲型的钥匙为 RA-172，乙型的钥匙为 RB-391。", direct, True, 2),
            (ambiguous, direct, True, 2),
        ):
            with self.subTest(first=first, second=second, searched=searched):
                ask.side_effect = [
                    (first, searched), (second, True), ("丙型钥匙编号资料未提及。", True),
                    ("甲型封套编号为 RA-172。丙型钥匙编号资料未提及。", True),
                ]
                self.assertEqual(run_workstation_suite("structured", {}), expected)


class ProfileTests(unittest.TestCase):
    @patch("character_knowledge_live.api")
    def test_character_modes(self, api):
        api.side_effect = lambda _method, _path, payload, **_kwargs: (payload, 0)
        legacy = create_character("legacy_role", "林灯")
        structured = create_character("structured_role", "林灯", "structured")
        self.assertNotIn("profile", legacy)
        self.assertTrue(legacy["persona"])
        self.assertEqual(structured["persona"], "")
        self.assertEqual(structured["profile"]["schema_version"], 1)
        self.assertIn("林灯", structured["profile"]["identity"])

    @patch("character_knowledge_live.api")
    def test_custom_profile_applies_to_both_modes(self, api):
        api.side_effect = lambda _method, _path, payload, **_kwargs: (payload, 0)
        fields = {"identity": "工作站技术支持。", "speech_style": "简明。"}
        legacy = create_character("legacy_tech", "岑松", profile_fields=fields)
        structured = create_character("structured_tech", "岑松", "structured", profile_fields=fields)
        self.assertEqual(legacy["persona"], "工作站技术支持。简明。")
        self.assertEqual(structured["profile"], {"schema_version": 1, **fields})


if __name__ == "__main__":
    unittest.main()
