import json
from pathlib import Path
import tempfile
import unittest

from voice_latency_report import percentile, summarize


def event(key, clock, name, start, end, *, kind="audio", first=None):
    return {"key": f"1:{key}", "clock": clock, "name": name, "kind": kind,
            "start_ms": start, "end_ms": end, "duration_ms": end - start,
            "first_output_latency_ms": first}


class VoiceLatencyReportTest(unittest.TestCase):
    def test_separates_physical_from_browser_and_server_times(self):
        browser = "browser_monotonic_ms"
        server = "server_epoch_ms"
        records = [
            event(-3, browser, "VAD", 100, 800),
            event(-8, browser, "Output estimate", 1120, 1170),
            event(1, server, "Model", 1700000000000, 1700000000240, kind="model", first=80),
            event(2, server, "TTS waiting prompt", 1700000000100, 1700000000240),
        ]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "turn.json").write_text(json.dumps({"records": records}), encoding="utf-8")
            manifest = root / "trials.csv"
            manifest.write_text(
                "trial,environment,connection,scenario,result,speech_end_ms,reply_onset_ms,"
                "waiting_onset_ms,trace\n"
                "1,local,warm,tool,ok,3000,4500,4000,turn.json\n"
                "2,local,warm,tool,failed,,,,\n", encoding="utf-8",
            )
            group = summarize(manifest)[("local", "warm", "tool")]
        self.assertEqual(group["total"], 2)
        self.assertEqual(group["failed"], 1)
        self.assertEqual(group["waiting"], 1)
        self.assertEqual(group["metrics"]["speech_end_to_audible_reply"], [1500])
        self.assertEqual(group["metrics"]["speech_end_to_waiting_audio"], [1000])
        self.assertEqual(group["metrics"]["vad_frame_to_device_estimate"], [1070])
        self.assertEqual(group["metrics"]["llm_first_output"], [80])

    def test_nearest_rank_percentile(self):
        self.assertEqual(percentile([200, 100, 300, 400], .5), 200)
        self.assertEqual(percentile([200, 100, 300, 400], .95), 400)


if __name__ == "__main__":
    unittest.main()
