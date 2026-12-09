"""Paid, opt-in two-role example ablation on a disposable PersonaOS server."""
import copy
import json
import uuid
from pathlib import Path

from character_knowledge_live import apply_device, report_metrics, turn_metrics
from voice_live import api, request

FIXTURES = Path(__file__).resolve().parents[2] / "docs/examples/persona-demo-profiles.json"
PLAN = "蓝石远征"
QUESTIONS = (
    "我今天打游戏连续输了好几次，心情很差。",
    f"我给下一次挑战取名叫{PLAN}，在这段聊天里记住它，再给我一个简单目标。",
    "我刚才给那次挑战取的名字是什么？",
    "你是谁？我刚才一直在和你聊什么？",
)


def role_payload(fixture, enabled):
    payload = copy.deepcopy(fixture)
    payload["code"] += "_on" if enabled else "_off"
    for example in payload["profile"]["examples"]:
        example["enabled"] = enabled
    return payload


def read_turn(data, content_type, elapsed_ms, name, enabled, index):
    assert content_type == "application/x-ndjson", content_type
    frames = [json.loads(line) for line in data.splitlines()]
    assert frames and frames[-1]["type"] == "done", "turn did not complete"
    assert not any(f["type"] in ("trace_gap", "error") for f in frames), "incomplete trajectory"
    reply = frames[-1]["reply"]
    assert reply["character_name"] == name and reply["reply"].strip(), reply
    events = [f["event"] for f in frames if f["type"] == "trace"]
    metrics = turn_metrics(events, elapsed_ms)
    assert metrics["structured"] and metrics["model_calls"] == 1, metrics
    assert not any(e["kind"] in ("rag", "tool") for e in events), "unexpected retrieval/tool"
    diagnostic = json.loads(next(e["output"] for e in events if e["kind"] == "prompt" and e["phase"] == "end"))
    decisions = diagnostic.get("examples", [])
    assert len(decisions) == 2, decisions
    assert all(d["Selected"] == enabled for d in decisions), decisions
    blocks = {b["ID"] for b in diagnostic["blocks"]}
    assert ("history" in blocks) == (index > 0), blocks
    assert ("dialog_examples" in blocks) == enabled, blocks
    return reply["reply"], metrics


def run_role(fixture, enabled):
    payload = role_payload(fixture, enabled)
    role, _ = api("POST", "/api/characters", payload, expected=201)
    assert role["profile"] == payload["profile"], "profile not preserved"
    device = apply_device(payload["code"], role)
    session = str(uuid.uuid4())
    label = payload["code"]
    samples = []
    checks = []
    for index, question in enumerate(QUESTIONS):
        data, content_type, elapsed = request("POST", "/api/demo/chat?trajectory=1", {
            "device_type_id": device, "message": question,
            "remember": False, "session_id": session,
        }, accept="application/x-ndjson")
        reply, metrics = read_turn(data, content_type, elapsed, role["name"], enabled, index)
        samples.append(metrics)
        print("PERSONA TURN: " + json.dumps({
            "variant": label, "turn": index + 1, "question": question,
            "reply": reply, "metrics": metrics,
        }, ensure_ascii=False), flush=True)
        if index == 2:
            checks.append(PLAN in reply)
    report_metrics(label, samples)
    return all(checks)


def main():
    api("POST", "/api/auth/login", {
        "username": "ciadmin", "password": "ci-administrator-only",
    })
    fixtures = json.loads(FIXTURES.read_text(encoding="utf-8"))
    outcomes = []
    for fixture in fixtures:
        for enabled in (False, True):
            outcomes.append(run_role(fixture, enabled))
    if not all(outcomes):
        print("FAIL: one or more session recall checks failed; inspect PERSONA TURN records.", flush=True)
        raise SystemExit(1)
    print("PASS: engineering checks and session recall; persona fidelity still requires human review.", flush=True)


if __name__ == "__main__":
    main()
