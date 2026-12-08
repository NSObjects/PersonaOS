"""Paid character knowledge acceptance against the disposable Demo server."""

import json
import uuid
from pathlib import Path

from knowledge_assertions import MIST_BADGE, REEF_BADGE, assess_unknown_key, assert_unknown_identifier
from voice_live import api, request


LORE = Path(__file__).resolve().parents[2] / "docs/examples/character-lore-mist-lighthouse.md"
PERSONA = (
    "你是耐心又务实的守灯人，先安慰，再给一个具体的小办法。"
    "有人来打招呼时用口头禅「慢慢来，先把灯点亮。」开头。"
    "对于资料未覆盖的角色或剧情事实，明确说明「资料未提及。」"
)
FACT_QUESTION = "你的守灯徽章识别号是什么？"


def create_character(code, name):
    character, _ = api("POST", "/api/characters", {
        "code": code, "name": name, "persona": PERSONA,
    }, expected=201)
    return character


def import_lore(code, name, filename, text):
    knowledge, _ = api("POST", "/api/capability-resources", {
        "kind": "knowledge_base", "code": code, "name": name,
        "provider": "redis", "enabled": True,
        "knowledge_filename": filename, "knowledge_text": text,
    }, expected=201)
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
    versions = [item["reference"] for item in active.get("knowledge_bases") or []]
    assert versions == ([knowledge["reference"]] if knowledge else []), versions
    return device["id"]


def ask(device_id, name, question):
    data, content_type, _ = request(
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
    print(
        f"KNOWLEDGE TRACE: model_starts={len(model_start)} model_ends={len(model_end)} "
        f"advertised={advertised} requested={requested} tool_events={len(executed)} "
        f"finish_reasons={[event.get('finish_reason', '') for event in model_end]} "
        f"retrieved={searched}",
        flush=True,
    )
    print(f"{name} · {question} · retrieved={searched} · {reply['reply']}", flush=True)
    return reply["reply"], searched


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


def main():
    api("POST", "/api/auth/login", {
        "username": "ciadmin", "password": "ci-administrator-only",
    })
    mist = create_character("lore_demo_mist", "林灯")
    reef = create_character("lore_demo_reef", "舟白")
    lore = import_lore("lore_demo_mist_docs", "雾港来信角色资料", LORE.name, LORE.read_text(encoding="utf-8"))
    other_lore = import_lore(
        "lore_demo_reef_docs", "礁湾角色资料", "reef.md",
        "来源：原创测试角色舟白档案 v1。舟白在礁湾值守，守灯徽章识别号是 JY-7361。",
    )
    assert_source(lore)
    grounded = apply_device("lore_mist_grounded", mist, lore)
    persona_only = apply_device("lore_mist_persona", mist)
    other = apply_device("lore_reef_grounded", reef, other_lore)

    reply, searched = ask(grounded, mist["name"], FACT_QUESTION)
    assert searched and MIST_BADGE in reply and REEF_BADGE not in reply, reply
    reply, searched = ask(persona_only, mist["name"], FACT_QUESTION)
    assert not searched, reply
    assert_unknown_identifier(reply)
    reply, searched = ask(other, reef["name"], FACT_QUESTION)
    assert searched and REEF_BADGE in reply and MIST_BADGE not in reply, reply
    reply, searched = ask(grounded, mist["name"], "谁和你住在一起？你们住在哪儿？")
    assert searched and "林栀" in reply and "白阶灯塔" in reply, reply
    reply, searched = ask(grounded, mist["name"], "第2集停电时，你用什么给回港的船指路？")
    assert searched and "铜铃" in reply, reply
    reply, searched = ask(grounded, mist["name"], "你的灯塔钥匙编号是多少？")
    assert searched, reply
    strict_unknown = assess_unknown_key(reply)
    if not strict_unknown:
        print("REVIEW REQUIRED: unknown key response contains the known badge identifier", flush=True)
    for device_id in (persona_only, grounded):
        reply, searched = ask(device_id, mist["name"], "你好！今天我有点累，想聊两句。")
        assert not searched and reply.startswith("慢慢来，先把灯点亮"), reply

    if not strict_unknown:
        print("REVIEW REQUIRED: unknown fact grounding/concision; remaining character checks passed", flush=True)
        raise SystemExit(2)
    print("PASS: source traceability, character persona, episode facts, unknown facts and corpus isolation", flush=True)


if __name__ == "__main__":
    main()
