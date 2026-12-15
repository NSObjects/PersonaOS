"""Summarize physical vision QA from annotations and exported device traces."""

import argparse
import csv
import json
from pathlib import Path

from voice_latency_report import acoustic_delta, percentile


def trace_evidence(trace):
    if trace["schema_version"] != 1 or trace["dropped_events"] or not trace["events"]:
        raise ValueError("a complete device trace is required")
    calls = 0
    images = 0
    starts = {}
    first_text_ms = None
    for event in trace["events"]:
        phase = event["phase"]
        if event["name"] == "get_current_view":
            if event["kind"] == "tool" and phase == "start":
                calls += 1
            if event["kind"] == "vision" and phase == "end":
                metrics = event.get("vision")
                if not metrics:
                    raise ValueError("vision completion is missing metrics")
                images += metrics["outcome"] == "ok"
        if event["kind"] == "audio" and event["name"] == "Spoken reply text":
            if phase == "start":
                starts[event["id"]] = event["time_ms"]
            if phase == "first_output" and first_text_ms is None:
                first_text_ms = event["time_ms"] - starts[event["id"]]
    if images > calls or (first_text_ms is not None and first_text_ms < 0):
        raise ValueError("inconsistent device trace")
    return calls, images, first_text_ms


def report(manifest):
    counts = {kind: dict(total=0, correct=0, calls=0, failed=0, missing=0)
              for kind in ("visual", "ordinary")}
    trials = set()
    turns = set()
    timings = {kind: [[], [], []] for kind in counts}
    with manifest.open(encoding="utf-8", newline="") as source:
        for row in csv.DictReader(source):
            trial, kind, result = (row[key] for key in ("trial", "kind", "result"))
            if not trial or trial in trials or kind not in counts or result not in {"correct", "incorrect", "failed"}:
                raise ValueError(f"invalid trial {trial!r}")
            trials.add(trial)
            group = counts[kind]
            group["total"] += 1
            group["failed"] += result == "failed"
            if not row["trace"]:
                group["missing"] += 1
                continue
            trace = json.loads((manifest.parent / row["trace"]).read_text(encoding="utf-8"))
            turn = (trace["device_id"], trace["session_id"], trace["turn"])
            if turn in turns:
                raise ValueError(f"{trial}: duplicate device turn")
            turns.add(turn)
            calls, images, first_text_ms = trace_evidence(trace)
            group["calls"] += calls
            if trace.get("failure"):
                if result != "failed":
                    raise ValueError(f"{trial}: device trace reports failure")
                continue
            if result == "failed":
                continue
            if kind == "ordinary" and not any(
                event["kind"] == "prompt" and event["phase"] == "end"
                and event.get("vision_tool_enabled") is True for event in trace["events"]
            ):
                print(f"{trial}: missing evidence that the camera tool was enabled")
                group["missing"] += 1
                continue
            audible = acoustic_delta(row, "speech_end_ms", "reply_onset_ms")
            if audible is None or first_text_ms is None:
                group["missing"] += 1
                continue
            for series, value in zip(timings[kind], (first_text_ms, audible, trace["duration_ms"]), strict=True):
                series.append(value)
            group["correct"] += result == "correct" and (kind == "ordinary" or images > 0)
    for kind, group in counts.items():
        print(f"{kind}: {group}")
        for name, samples in zip(("reply_first_text", "audible_reply", "turn_duration"), timings[kind], strict=True):
            if samples:
                print(f"  {name} ms, n={len(samples)} p50={percentile(samples, .5):.1f} "
                      f"p95={percentile(samples, .95):.1f}")
    visual, ordinary = counts["visual"], counts["ordinary"]
    return (all(g["total"] >= 10 and not g["missing"] for g in counts.values())
            and 5 * visual["correct"] >= 4 * visual["total"]
            and ordinary["calls"] == 0 and ordinary["total"] - ordinary["failed"] >= 10)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("manifest", type=Path)
    args = parser.parse_args()
    try:
        passed = report(args.manifest)
    except (OSError, ValueError, KeyError, TypeError) as error:
        parser.error(str(error))
    if not passed:
        raise SystemExit(2)


if __name__ == "__main__":
    main()
