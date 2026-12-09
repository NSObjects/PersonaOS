import json
import unittest

from persona_style_live import FIXTURES, QUESTIONS, SMALL_IDS, VARIANTS, read_turn, role_payload


class PersonaFixturesTest(unittest.TestCase):
    def test_fixtures_are_distinct_and_ablation_changes_only_flags(self):
        fixtures = json.loads(FIXTURES.read_text(encoding="utf-8"))
        self.assertEqual(len(fixtures), 2)
        self.assertNotEqual(fixtures[0]["profile"]["speech_style"], fixtures[1]["profile"]["speech_style"])
        for fixture in fixtures:
            profiles = []
            for variant in VARIANTS:
                payload = role_payload(fixture, variant)
                self.assertTrue(payload.pop("code").endswith("_" + variant))
                examples = payload["profile"]["examples"]
                self.assertEqual(len(examples), 16)
                self.assertEqual(len({e["id"] for e in examples}), 16)
                active = {e["id"] for e in examples if e["enabled"]}
                self.assertEqual(len(active), {"off": 0, "small": 2, "rich": 16}[variant])
                if variant == "small":
                    self.assertEqual(active, SMALL_IDS[fixture["code"]])
                for example in examples:
                    self.assertNotIn(example["messages"][0]["content"], QUESTIONS)
                    example["enabled"] = True
                profiles.append(payload)
            self.assertEqual(profiles[0], profiles[1])
            self.assertEqual(profiles[1], profiles[2])
        self.assertEqual(len(QUESTIONS), 8)

    def test_trace_verifies_selection_and_history(self):
        def trace(enabled, later):
            blocks = [{"ID": "character_profile"}]
            if enabled:
                blocks.append({"ID": "dialog_examples"})
            if later:
                blocks.append({"ID": "history"})
            diagnostic = {"structured": True, "input_runes": 400, "blocks": blocks,
                          "examples": [{"ID": "one", "Selected": enabled,
                                        "Reason": "selected" if enabled else "disabled"}]}
            events = [
                {"kind": "prompt", "phase": "end", "id": 1, "time_ms": 1, "output": json.dumps(diagnostic)},
                {"kind": "model", "phase": "start", "id": 2, "time_ms": 2},
                {"kind": "model", "phase": "end", "id": 2, "time_ms": 10},
            ]
            frames = [{"type": "trace", "event": e} for e in events]
            frames.append({"type": "done", "reply": {"character_name": "test", "reply": "hello"}})
            return "\n".join(json.dumps(f) for f in frames).encode()
        on = {"one": {"Selected": True, "Reason": "selected"}}
        off = {"one": {"Selected": False, "Reason": "disabled"}}
        read_turn(trace(True, True), "application/x-ndjson", 10, "test", on, 1)
        read_turn(trace(False, False), "application/x-ndjson", 10, "test", off, 0)
        with self.assertRaises(AssertionError):
            read_turn(trace(False, True), "application/x-ndjson", 10, "test", on, 1)
        with self.assertRaises(AssertionError):
            read_turn(trace(True, False), "application/x-ndjson", 10, "test", on, 1)


if __name__ == "__main__":
    unittest.main()
