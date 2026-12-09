import json
import unittest

from persona_style_live import FIXTURES, QUESTIONS, read_turn, role_payload


class PersonaFixturesTest(unittest.TestCase):
    def test_fixtures_are_distinct_and_ablation_changes_only_flags(self):
        fixtures = json.loads(FIXTURES.read_text(encoding="utf-8"))
        self.assertEqual(len(fixtures), 2)
        self.assertNotEqual(fixtures[0]["profile"]["speech_style"], fixtures[1]["profile"]["speech_style"])
        for fixture in fixtures:
            off, on = role_payload(fixture, False), role_payload(fixture, True)
            self.assertNotEqual(off.pop("code"), on.pop("code"))
            self.assertEqual(len(on["profile"]["examples"]), 2)
            for example in off["profile"]["examples"]:
                self.assertFalse(example["enabled"])
                example["enabled"] = True
            self.assertEqual(off, on)
        self.assertEqual(len(QUESTIONS), 4)

    def test_trace_verifies_selection_and_history(self):
        def trace(enabled, later):
            blocks = [{"ID": "character_profile"}]
            if enabled:
                blocks.append({"ID": "dialog_examples"})
            if later:
                blocks.append({"ID": "history"})
            diagnostic = {"structured": True, "input_runes": 400, "blocks": blocks,
                          "examples": [{"Selected": enabled}, {"Selected": enabled}]}
            events = [
                {"kind": "prompt", "phase": "end", "id": 1, "time_ms": 1, "output": json.dumps(diagnostic)},
                {"kind": "model", "phase": "start", "id": 2, "time_ms": 2},
                {"kind": "model", "phase": "end", "id": 2, "time_ms": 10},
            ]
            frames = [{"type": "trace", "event": e} for e in events]
            frames.append({"type": "done", "reply": {"character_name": "test", "reply": "hello"}})
            return "\n".join(json.dumps(f) for f in frames).encode()
        read_turn(trace(True, True), "application/x-ndjson", 10, "test", True, 1)
        read_turn(trace(False, False), "application/x-ndjson", 10, "test", False, 0)
        with self.assertRaises(AssertionError):
            read_turn(trace(False, True), "application/x-ndjson", 10, "test", True, 1)
        with self.assertRaises(AssertionError):
            read_turn(trace(True, False), "application/x-ndjson", 10, "test", True, 1)


if __name__ == "__main__":
    unittest.main()
