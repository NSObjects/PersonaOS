"""Offline tests for the paid character acceptance harness."""

import json
import unittest
from unittest.mock import patch

from character_knowledge_live import create_character, turn_metrics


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


if __name__ == "__main__":
    unittest.main()
