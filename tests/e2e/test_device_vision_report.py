from contextlib import redirect_stdout
from io import StringIO
import json
from pathlib import Path
import tempfile
import unittest

from device_vision_report import report, trace_evidence


def event(kind, name, phase, event_id, time, **fields):
    return {"kind": kind, "name": name, "phase": phase, "id": event_id, "time_ms": time, **fields}


def device_trace(turn, *, outcome=None, dropped=0):
    events = [event("audio", "Spoken reply text", "start", 1, 200),
              event("prompt", "Prompt Compiler", "end", 5, 210, vision_tool_enabled=True),
              event("model", "AgenticModel", "first_output", 2, 250),
              event("audio", "Spoken reply text", "first_output", 1, 350)]
    if outcome:
        name = "get_current_view"
        events.extend([event("tool", name, "start", 3, 380),
                       event("vision", name, "end", 4, 510, vision={"outcome": outcome})])
    return {"schema_version": 1, "device_id": 4, "session_id": "test-session",
            "turn": turn, "duration_ms": 2200, "dropped_events": dropped, "events": events}


class DeviceVisionReportTest(unittest.TestCase):
    def test_trace_counts_attempts_even_when_image_is_unavailable(self):
        self.assertEqual(trace_evidence(device_trace(1, outcome="unavailable")), (1, 0, 150))
        with self.assertRaisesRegex(ValueError, "complete device trace"):
            trace_evidence(device_trace(1, dropped=1))

    def test_physical_acceptance_gates(self):
        cases = (
            ("eight correct", 10, 8, False, False, False, True),
            ("seven correct", 10, 7, False, False, False, False),
            ("vision off", 10, 8, False, False, False, False),
            ("old export", 10, 8, False, False, False, False),
            ("nine ordinary", 9, 8, False, False, False, False),
            ("unnecessary call", 10, 8, True, False, False, False),
            ("missing trace", 10, 8, False, True, False, False),
            ("correct without an image", 10, 8, False, False, True, False),
        )
        for label, ordinary, correct, extra_call, missing, no_image, want in cases:
            with self.subTest(label=label), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                rows = ["trial,kind,result,trace,speech_end_ms,reply_onset_ms"]
                for turn in range(10 + ordinary):
                    visual = turn < 10
                    kind = "visual" if visual else "ordinary"
                    result = "correct" if not visual or turn < correct else "incorrect"
                    outcome = "ok" if visual else None
                    if (extra_call and turn == 10) or (no_image and turn == 0):
                        outcome = "unavailable"
                    trace_path = root / f"trace-{turn}.json"
                    data = device_trace(turn + 1, outcome=outcome)
                    if turn == 10 and label in {"vision off", "old export"}:
                        prompt = data["events"][1]
                        if label == "vision off":
                            prompt["vision_tool_enabled"] = False
                        else:
                            del prompt["vision_tool_enabled"]
                    trace_path.write_text(json.dumps(data))
                    trace = "" if missing and turn == 10 else trace_path.name
                    rows.append(f"{turn},{kind},{result},{trace},1000,1520")
                manifest = root / "trials.csv"
                manifest.write_text("\n".join(rows) + "\n")
                output = StringIO()
                with redirect_stdout(output):
                    got = report(manifest)
                self.assertEqual(got, want, output.getvalue())
                self.assertIn("audible_reply ms", output.getvalue())


if __name__ == "__main__":
    unittest.main()
