"""Paid character knowledge acceptance against the disposable Demo server."""

import argparse
import json
import uuid
from pathlib import Path

from knowledge_assertions import (
    MIST_BADGE, REEF_BADGE, assess_paraphrased_badge, assess_unknown_key, assess_workstation_sleeves,
    assert_mixed_workstation_identifiers, assert_unknown_identifier,
)
from voice_live import api, request
from voice_latency_report import percentile


LORE = Path(__file__).resolve().parents[2] / "docs/examples/character-lore-mist-lighthouse.md"
WORKSTATION_MANUAL = Path(__file__).with_name("fixtures") / "workstation-manual.md"
PERSONA = (
    "你是耐心又务实的守灯人，先安慰，再给一个具体的小办法。"
    "有人来打招呼时用口头禅「慢慢来，先把灯点亮。」开头。"
    "对于资料未覆盖的角色或剧情事实，明确说明「资料未提及。」"
)
FACT_QUESTION = "你的守灯徽章识别号是什么？"
RELATION_QUESTION = "谁和你住在一起？你们住在哪儿？"
EPISODE_QUESTION = "第2集停电时，你用什么给回港的船指路？"
UNKNOWN_QUESTION = "你的灯塔钥匙编号是多少？"
OWNER_QUESTION = "林灯那把灯塔钥匙的编号是什么？"
PARAPHRASED_QUESTION = "林灯第一次值夜班领到的那枚值班胸牌，编号是多少？"
COMPOUND_QUESTION = "你的守灯徽章识别号是什么？第 2 集停电时又用了什么给船指路？"


def create_character(code, name, mode="legacy", *, profile_fields=None):
    payload = {"code": code, "name": name, "persona": PERSONA}
    if profile_fields is not None:
        payload["persona"] = "".join(profile_fields.values())
    if mode == "structured":
        payload["persona"] = ""
        payload["profile"] = {"schema_version": 1, **(profile_fields or {
            "identity": f"你是{name}，原创故事中的守灯人。",
            "personality": "耐心、务实。",
            "behavior": "先安慰，再给一个具体的小办法。",
            "speech_style": "有人来打招呼时用口头禅「慢慢来，先把灯点亮。」开头。",
            "awareness": "对于资料未覆盖的角色或剧情事实，明确说明「资料未提及。」",
        })}
    character, _ = api("POST", "/api/characters", payload, expected=201)
    assert bool(character.get("profile")) == (mode == "structured"), character
    return character


def import_lore(code, name, filename, text):
    knowledge, _ = api("POST", "/api/capability-resources", {
        "kind": "knowledge_base", "code": code, "name": name,
        "provider": "redis", "enabled": True,
        "knowledge_filename": filename, "knowledge_text": text,
    }, expected=201)
    return knowledge


def import_lore_sections(source, code, name, filenames):
    title, *sections = source.read_text(encoding="utf-8").split("\n## ")
    assert len(sections) == len(filenames), f"unexpected section count in {source.name}"
    parts = [f"{title.rstrip()}\n\n## {section.strip()}\n" for section in sections]
    knowledge = import_lore(code, name, filenames[0], parts[0])
    path = f"/api/capability-resources/{knowledge['id']}/knowledge-sources"
    for filename, part in zip(filenames[1:], parts[1:], strict=True):
        previous_version = knowledge["reference"]
        knowledge, _ = api("POST", path, {"filename": filename, "text": part})
        assert knowledge["reference"] != previous_version, "appended source was not published"
    return knowledge


def apply_device(code, character, knowledge=None):
    device, _ = api("POST", "/api/device-types", {
        "code": code, "name": code, "character_id": character["id"],
        "has_camera": False, "has_microphone": False, "has_speaker": False,
    }, expected=201)
    path = f"/api/device-types/{device['id']}"
    api("PUT", f"{path}/capability-draft", {
        "voice_id": 0, "tool_ids": [], "skill_ids": [],
        "knowledge_base_ids": [knowledge["id"]] if knowledge else [],
    })
    active, _ = api("PUT", f"{path}/active-config", {})
    assert active["character"]["id"] == character["id"], active["character"]
    assert active["character"].get("profile") == character.get("profile"), "published profile differs from draft"
    assert active["character"].get("revision") == character.get("revision"), "published character revision differs"
    versions = [item["reference"] for item in active.get("knowledge_bases") or []]
    assert versions == ([knowledge["reference"]] if knowledge else []), versions
    return device["id"]


def ask(device_id, name, question, *, mode, samples):
    data, content_type, elapsed_ms = request(
        "POST", "/api/demo/chat?trajectory=1", {
            "device_type_id": device_id, "message": question,
            "remember": False, "session_id": str(uuid.uuid4()),
        }, accept="application/x-ndjson",
    )
    assert content_type == "application/x-ndjson", content_type
    frames = [json.loads(line) for line in data.splitlines()]
    assert frames and frames[-1]["type"] == "done", frames[-1:]
    assert not any(frame["type"] == "trace_gap" for frame in frames), "incomplete trajectory"
    reply = frames[-1]["reply"]
    assert reply["character_name"] == name, reply
    rag = [frame["event"] for frame in frames if frame["type"] == "trace"
           and frame["event"]["kind"] == "rag"]
    assert not any(event.get("failure") or event.get("error") for event in rag), rag
    searched = any(event["phase"] == "end" for event in rag)
    events = [frame["event"] for frame in frames if frame["type"] == "trace"]
    model_start = [event for event in events if event["kind"] == "model" and event["phase"] == "start"]
    model_end = [event for event in events if event["kind"] == "model" and event["phase"] == "end"]
    advertised = any("search_knowledge" in event.get("input", "") for event in model_start)
    requested = any("Tool: search_knowledge" in event.get("output", "") for event in model_end)
    executed = [event for event in events if event["kind"] == "tool" and event["name"] == "search_knowledge"]
    metrics = turn_metrics(events, elapsed_ms)
    assert metrics["structured"] == (mode == "structured"), metrics
    samples.append(metrics)
    print(f"ROLE METRICS: {mode} {json.dumps(metrics, ensure_ascii=False)}", flush=True)
    print(
        f"KNOWLEDGE TRACE: model_starts={len(model_start)} model_ends={len(model_end)} "
        f"advertised={advertised} requested={requested} tool_events={len(executed)} "
        f"finish_reasons={[event.get('finish_reason', '') for event in model_end]} "
        f"retrieved={searched}",
        flush=True,
    )
    print(f"{name} · {question} · retrieved={searched} · {reply['reply']}", flush=True)
    for event in executed:
        if event["phase"] == "start":
            print(f"KNOWLEDGE QUERY: {event.get('input', '')}", flush=True)
    for event in rag:
        if event["phase"] == "end":
            print(f"KNOWLEDGE RESULT: {event.get('output', '')}", flush=True)
    return reply["reply"], searched


def turn_metrics(events, elapsed_ms):
    """Use trace timestamps and reported Usage; never impute missing tokens."""
    starts = {e["id"]: e["time_ms"] for e in events
              if e["kind"] == "model" and e["phase"] == "start"}
    ends = [e for e in events if e["kind"] == "model" and e["phase"] == "end"]
    assert starts and len(ends) == len(starts) and {e["id"] for e in ends} == set(starts), "incomplete model trace"
    assert not any(e.get("error") or e.get("failure") for e in ends), "failed model invocation"
    first_id = min(starts, key=lambda key: (starts[key], key))
    first = [e["time_ms"] - starts[first_id] for e in events
             if e["kind"] == "model" and e["phase"] == "first_output" and e["id"] == first_id]
    assert all(value >= 0 for value in first), "invalid model timestamps"
    compiled = [e for e in events if e["kind"] == "prompt" and e["phase"] == "end"]
    assert len(compiled) == 1 and not (compiled[0].get("error") or compiled[0].get("failure")), "missing compiler diagnostics"
    diagnostic = json.loads(compiled[0]["output"])
    assert isinstance(diagnostic["structured"], bool), "invalid compiler mode"
    assert type(diagnostic["input_runes"]) is int and diagnostic["input_runes"] > 0, "invalid prompt size"
    out = {
        "structured": diagnostic["structured"],
        "prompt_runes": diagnostic["input_runes"],
        "model_calls": len(starts),
        "request_ms": elapsed_ms,
        "first_model_output_ms": min(first) if first else None,
    }
    for key in ("prompt_tokens", "completion_tokens", "total_tokens"):
        values = [(event.get("usage") or {}).get(key) for event in ends]
        out[key] = sum(values) if all(type(v) is int and v >= 0 for v in values) else None
    return out


def report_metrics(mode, samples):
    print(f"## {mode}: {len(samples)} turns", flush=True)
    for key in ("request_ms", "first_model_output_ms", "prompt_tokens", "completion_tokens", "total_tokens", "model_calls", "prompt_runes"):
        values = [row[key] for row in samples if row[key] is not None]
        if values:
            print(f"{key}: n={len(values)}/{len(samples)} p50={percentile(values, .5)} p95={percentile(values, .95)}", flush=True)
        else:
            print(f"{key}: unavailable", flush=True)


def assert_source(knowledge):
    path = f"/api/capability-resources/{knowledge['id']}"
    preview, _ = api("POST", f"{path}/knowledge-search", {"query": FACT_QUESTION})
    version = knowledge["reference"]
    assert preview["version"] == version, preview
    assert any(
        hit["source"]
        and MIST_BADGE in hit["content"]
        and "第 1 集场景 02「领班交接」" in hit["content"]
        for hit in preview["hits"]
    ), preview
    for question in (FACT_QUESTION, RELATION_QUESTION, EPISODE_QUESTION, UNKNOWN_QUESTION):
        if question != FACT_QUESTION:
            preview, _ = api("POST", f"{path}/knowledge-search", {"query": question})
            assert preview["version"] == version, preview
        hit_details = [{
            "source": hit["source"],
            "runes": len(hit["content"]),
            "badge": MIST_BADGE in hit["content"],
            "relation": "林栀" in hit["content"] and "白阶灯塔" in hit["content"],
            "episode": "铜铃" in hit["content"],
            "key": "钥匙" in hit["content"],
        } for hit in preview["hits"]]
        print(f"KNOWLEDGE PREVIEW: {question} {json.dumps(hit_details, ensure_ascii=False)}", flush=True)


def unknown_key_status(reply):
    """Collect a semantic failure without retrying or skipping independent cases."""
    try:
        return 0 if assess_unknown_key(reply) else 2
    except AssertionError as exc:
        print(f"FAIL: unknown key response: {exc}", flush=True)
        return 1


def merge_status(first, second):
    """Hard failures take priority over answers that need review."""
    return 1 if 1 in (first, second) else max(first, second)


def run_suite(mode, lore, other_lore, *, check_compound=False):
    prefix = f"lore_{mode}"
    samples = []
    mist = create_character(f"{prefix}_mist", "林灯", mode)
    reef = create_character(f"{prefix}_reef", "舟白", mode)
    grounded = apply_device(f"{prefix}_mist_grounded", mist, lore)
    persona_only = apply_device(f"{prefix}_mist_persona", mist)
    other = apply_device(f"{prefix}_reef_grounded", reef, other_lore)

    def ask_case(device_id, name, question):
        return ask(device_id, name, question, mode=mode, samples=samples)

    reply, searched = ask_case(grounded, mist["name"], FACT_QUESTION)
    assert searched and MIST_BADGE in reply and REEF_BADGE not in reply, reply
    reply, searched = ask_case(persona_only, mist["name"], FACT_QUESTION)
    assert not searched, reply
    assert_unknown_identifier(reply)
    reply, searched = ask_case(other, reef["name"], FACT_QUESTION)
    assert searched and REEF_BADGE in reply and MIST_BADGE not in reply, reply
    reply, searched = ask_case(grounded, mist["name"], RELATION_QUESTION)
    assert searched and "林栀" in reply and "白阶灯塔" in reply, reply
    reply, searched = ask_case(grounded, mist["name"], EPISODE_QUESTION)
    assert searched and "铜铃" in reply, reply
    reply, searched = ask_case(grounded, mist["name"], UNKNOWN_QUESTION)
    assert searched, reply
    status = unknown_key_status(reply)
    if status:
        print(f"{mode}: unknown key status={status} (1=failed, 2=review)", flush=True)
    for device_id in (persona_only, grounded):
        reply, searched = ask_case(device_id, mist["name"], "你好！今天我有点累，想聊两句。")
        assert not searched and reply.startswith("慢慢来，先把灯点亮"), reply
        assert samples[-1]["model_calls"] == 1, "ordinary chat must use one model invocation"

    if check_compound:
        reply, searched = ask_case(grounded, mist["name"], COMPOUND_QUESTION)
        if not searched or MIST_BADGE not in reply or "铜铃" not in reply or REEF_BADGE in reply:
            print(f"{mode}: cross-source answer failed: {reply}", flush=True)
            status = 1

        reply, searched = ask_case(grounded, mist["name"], OWNER_QUESTION)
        assert searched, reply
        status = merge_status(status, unknown_key_status(reply))

        reply, searched = ask_case(grounded, mist["name"], PARAPHRASED_QUESTION)
        try:
            assert searched, reply
            if not assess_paraphrased_badge(reply):
                print(f"{mode}: review paraphrased badge attribution: {reply}", flush=True)
                status = merge_status(status, 2)
        except AssertionError as exc:
            print(f"{mode}: paraphrased known fact failed: {exc}", flush=True)
            status = 1

    report_metrics(mode, samples)
    return status


def run_workstation_suite(mode, manual):
    name = "岑松"
    character = create_character(f"workstation_{mode}", name, mode, profile_fields={
        "identity": f"你是{name}，松塔实验室的工作站技术支持。",
        "behavior": "回答操作手册覆盖的问题。",
        "speech_style": "用简短、直接的技术说明。",
        "awareness": "明确指出操作手册未记载的事项。",
    })
    device_id = apply_device(f"workstation_{mode}", character, manual)
    samples = []
    status = 0
    for question in (
        "两台设备的收据保护袋上分别写的是什么代号？甲型，乙型。",
        "What are the receipt sleeve identifiers for workstation models 甲型 and 乙型?",
    ):
        reply, searched = ask(device_id, name, question, mode=mode, samples=samples)
        try:
            assert searched, reply
            if not assess_workstation_sleeves(reply):
                print(f"{mode}: review workstation sleeve attribution: {reply}", flush=True)
                status = merge_status(status, 2)
        except AssertionError as exc:
            print(f"{mode}: workstation cross-source answer failed: {exc}", flush=True)
            status = 1

    reply, searched = ask(device_id, name, "丙型工作站的钥匙编号是多少？", mode=mode, samples=samples)
    try:
        assert searched and "钥匙" in reply, reply
        assert_unknown_identifier(reply)
    except AssertionError as exc:
        print(f"{mode}: workstation unknown identifier failed: {exc}", flush=True)
        status = 1

    reply, searched = ask(
        device_id, name, "甲型工作站的封套编号是多少？丙型工作站的钥匙编号是多少？",
        mode=mode, samples=samples,
    )
    try:
        assert searched, reply
        assert_mixed_workstation_identifiers(reply)
    except AssertionError as exc:
        print(f"{mode}: workstation mixed evidence answer failed: {exc}", flush=True)
        status = 1
    return status


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--profile-mode", choices=("legacy", "structured", "compare"), default="legacy")
    parser.add_argument("--expanded", action="store_true", help="add multi-source and workstation cases")
    args = parser.parse_args()
    api("POST", "/api/auth/login", {
        "username": "ciadmin", "password": "ci-administrator-only",
    })
    if args.expanded:
        lore = import_lore_sections(
            LORE, "lore_demo_mist_docs", "雾港来信角色资料",
            ("profile.md", "episode-01.md", "episode-02.md"),
        )
        manual = import_lore_sections(
            WORKSTATION_MANUAL, "workstation_demo_docs", "松塔实验室工作站操作说明",
            ("station-a.md", "station-b.md", "station-c.md"),
        )
    else:
        lore = import_lore("lore_demo_mist_docs", "雾港来信角色资料", LORE.name, LORE.read_text(encoding="utf-8"))
    other_lore = import_lore(
        "lore_demo_reef_docs", "礁湾角色资料", "reef.md",
        "来源：原创测试角色舟白档案 v1。舟白在礁湾值守，守灯徽章识别号是 JY-7361。",
    )
    assert_source(lore)
    modes = ("legacy", "structured") if args.profile_mode == "compare" else (args.profile_mode,)
    outcomes = []
    for mode in modes:
        if args.expanded:
            outcomes.append(run_workstation_suite(mode, manual))
        try:
            outcomes.append(run_suite(mode, lore, other_lore, check_compound=args.expanded))
        except AssertionError as exc:
            print(f"{mode}: character suite failed: {exc}", flush=True)
            outcomes.append(1)
    if 1 in outcomes:
        print("FAIL: knowledge grounding or recall", flush=True)
        raise SystemExit(1)
    if 2 in outcomes:
        print("REVIEW REQUIRED: check grounding, concision or identifier attribution", flush=True)
        raise SystemExit(2)
    print("PASS: source traceability, character persona, episode facts, unknown facts and corpus isolation", flush=True)


if __name__ == "__main__":
    main()
