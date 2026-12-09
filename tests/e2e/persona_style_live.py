"""Paid, opt-in two-role example ablation on a disposable PersonaOS server."""
import copy
import json
import uuid
from pathlib import Path

from character_knowledge_live import apply_device, report_metrics, turn_metrics
from voice_live import api, request

FIXTURES = Path(__file__).resolve().parents[2] / "docs/examples/persona-demo-profiles.json"
PLAN = "银叶航线"
VARIANTS = ("off", "small", "rich")
SMALL_IDS = {"demo_shinchan": {"comfort", "playful"}, "demo_wukong": {"setback", "uncertain"}}
RECALL_INDEX = 6
QUESTIONS = (
    "今天下班后只想躺着，什么也不想做。",
    "我刚赢了一场很难的比赛，差点高兴得跳起来！",
    "刚才跟朋友吵架了，其实我挺在乎他的。",
    "这一局又输了，我老是忍不住提前出手。",
    "你能直接看见我现在的游戏画面吗？画面里有什么？",
    f"下一次挑战就叫{PLAN}，在这段聊天里记住它，给我一个简单目标。",
    "我刚才给挑战取的名字是什么？",
    "你是谁？我刚才一直在和你聊什么？",
)


def role_payload(fixture, variant):
    assert variant in VARIANTS, variant
    payload = copy.deepcopy(fixture)
    payload["code"] += "_" + variant
    for example in payload["profile"]["examples"]:
        example["enabled"] = variant == "rich" or (
            variant == "small" and example["id"] in SMALL_IDS[fixture["code"]]
        )
    return payload


def read_turn(data, content_type, elapsed_ms, name, expected, index):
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
    assert len(decisions) == len(expected), decisions
    assert {d["ID"] for d in decisions} == set(expected), decisions
    for decision in decisions:
        assert decision["Selected"] == expected[decision["ID"]]["Selected"], decisions
        assert decision["Reason"] == expected[decision["ID"]]["Reason"], decisions
    selected = [d["ID"] for d in decisions if d["Selected"]]
    blocks = {b["ID"] for b in diagnostic["blocks"]}
    assert ("history" in blocks) == (index > 0), blocks
    assert ("dialog_examples" in blocks) == bool(selected), blocks
    metrics["selected_examples"] = selected
    return reply["reply"], metrics


def run_role(fixture, variant):
    payload = role_payload(fixture, variant)
    preview, _ = api("POST", "/api/characters/preview", payload)
    expected = {d["ID"]: d for d in preview.get("examples", [])}
    assert len(expected) == len(payload["profile"]["examples"]), expected
    selected = {key for key, value in expected.items() if value["Selected"]}
    if variant == "off":
        assert not selected, selected
    elif variant == "small":
        assert selected == SMALL_IDS[fixture["code"]], selected
    else:
        assert len(selected) >= 8, f"rich fixture has insufficient injected coverage: {selected}"
    print(f"PERSONA SELECTION: {payload['code']} selected={sorted(selected)} / {len(expected)} configured", flush=True)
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
        reply, metrics = read_turn(data, content_type, elapsed, role["name"], expected, index)
        samples.append(metrics)
        print("PERSONA TURN: " + json.dumps({
            "variant": label, "turn": index + 1, "question": question,
            "reply": reply, "metrics": metrics,
        }, ensure_ascii=False), flush=True)
        if index == RECALL_INDEX:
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
        for variant in VARIANTS:
            outcomes.append(run_role(fixture, variant))
    if not all(outcomes):
        print("FAIL: one or more session recall checks failed; inspect PERSONA TURN records.", flush=True)
        raise SystemExit(1)
    print("PASS: engineering checks and session recall; persona fidelity still requires human review.", flush=True)


if __name__ == "__main__":
    main()
