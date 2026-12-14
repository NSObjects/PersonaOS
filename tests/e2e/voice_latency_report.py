"""Summarize browser traces and independently annotated acoustic recordings."""

import argparse
import csv
import json
import math
from collections import defaultdict
from pathlib import Path


BROWSER_STAGES = {
    "-3": "vad_decision",
    "-4": "capture_window",
    "-5": "recorder_drain",
    "-1": "asr_wait",
    "-6": "reply_first_packet",
    "-7": "first_decode",
    "-8": "device_output_estimate",
}


def trace_metrics(trace):
    values = {}
    speech_end = output = None
    waiting = False
    for stage in trace["records"]:
        browser = stage["clock"] == "browser_monotonic_ms"
        kind = BROWSER_STAGES.get(stage["key"].rsplit(":", 1)[-1]) if browser else None
        if kind and stage["duration_ms"] is not None:
            values[kind] = stage["duration_ms"]
            if kind == "vad_decision":
                speech_end = stage["start_ms"]
            elif kind == "device_output_estimate":
                output = stage["end_ms"]
        if not browser:
            first = stage["first_output_latency_ms"]
            if stage["kind"] == "model" and first is not None:
                values.setdefault("llm_first_output", first)
            if stage["name"] == "TTS audio stream" and first is not None:
                values["tts_first_packet"] = first
            if stage["name"] == "TTS waiting prompt":
                waiting = True
    if speech_end is not None and output is not None and output >= speech_end:
        values["vad_frame_to_device_estimate"] = output - speech_end
    return waiting, values


def acoustic_delta(row, start, end):
    if not row.get(start) or not row.get(end):
        return None
    first, last = float(row[start]), float(row[end])
    if not math.isfinite(first) or not math.isfinite(last) or first < 0 or last < first:
        raise ValueError(f"{row['trial']}: invalid timestamps for {start}/{end}")
    return last - first


def summarize(manifest, *, compare_vision=False):
    groups = defaultdict(lambda: {"total": 0, "failed": 0, "waiting": 0, "metrics": defaultdict(list)})
    seen = set()
    with manifest.open(encoding="utf-8", newline="") as source:
        for row in csv.DictReader(source):
            trial = row["trial"]
            key = tuple(row[column] for column in ("environment", "connection", "scenario"))
            if not trial or trial in seen or "" in key or row["result"] not in {"ok", "failed"}:
                raise ValueError(f"Invalid trial entry: {trial!r}")
            if compare_vision:
                vision = row.get("vision")
                if vision not in {"off", "on"}:
                    raise ValueError(f"{trial}: vision must be off or on")
                key += (vision,)
            seen.add(trial)
            group = groups[key]
            group["total"] += 1
            if row["result"] == "failed":
                group["failed"] += 1
                continue
            audible = acoustic_delta(row, "speech_end_ms", "reply_onset_ms")
            if audible is None:
                raise ValueError(f"{trial}: successful physical trial requires acoustic reply onset")
            values = {"speech_end_to_audible_reply": audible}
            for name, start, end in (
                ("speech_end_to_waiting_audio", "speech_end_ms", "waiting_onset_ms"),
                ("barge_in_to_audible_stop", "barge_onset_ms", "old_audio_stop_ms"),
            ):
                delta = acoustic_delta(row, start, end)
                if delta is not None:
                    values[name] = delta
            has_waiting = "speech_end_to_waiting_audio" in values
            if row.get("trace"):
                path = manifest.parent / row["trace"]
                waiting, timing = trace_metrics(json.loads(path.read_text(encoding="utf-8")))
                has_waiting |= waiting
                values.update(timing)
            group["waiting"] += has_waiting
            for name, value in values.items():
                group["metrics"][name].append(value)
    if not groups:
        raise ValueError("No trials in measurement manifest")
    return groups


def percentile(samples, quantile):
    return sorted(samples)[math.ceil(quantile * len(samples)) - 1]


def report_vision_comparison(groups):
    passed = True
    print("\n## Vision first-audio comparison")
    print("\n| Environment / connection / scenario | Off usable | On usable | P95 increase (ms) | Result |")
    print("| --- | ---: | ---: | ---: | --- |")
    for key in sorted({key[:-1] for key in groups}):
        off, on = (
            groups.get(key + (state,), {}).get("metrics", {}).get("speech_end_to_audible_reply", ())
            for state in ("off", "on")
        )
        if min(len(off), len(on)) < 20:
            delta = "—"
            result = "Incomplete (need 20 per group)"
        else:
            increase = percentile(on, .95) - percentile(off, .95)
            delta = f"{increase:+.1f}"
            result = "Pass" if increase <= 200 else "Over 200 ms"
        passed &= result == "Pass"
        print(f"| {' / '.join(key)} | {len(off)} | {len(on)} | {delta} | {result} |")
    return passed


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("manifest", type=Path)
    parser.add_argument("--compare-vision", action="store_true",
                        help="compare acoustic reply latency with vision off and on")
    args = parser.parse_args()
    groups = summarize(args.manifest, compare_vision=args.compare_vision)
    for key, group in sorted(groups.items()):
        failed, total = group["failed"], group["total"]
        print(f"\n## {' / '.join(key)}")
        print(f"\nAttempts: {total}, failed: {failed} ({failed / total:.1%}), "
              f"successful turns with waiting prompt: {group['waiting']}")
        print("\n| Metric (ms) | Samples | p50 | p95 |")
        print("| --- | ---: | ---: | ---: |")
        for name, samples in sorted(group["metrics"].items()):
            print(f"| {name} | {len(samples)} | {percentile(samples, .50):.1f} | "
                  f"{percentile(samples, .95):.1f} |")
    if args.compare_vision and not report_vision_comparison(groups):
        raise SystemExit(2)


if __name__ == "__main__":
    main()
