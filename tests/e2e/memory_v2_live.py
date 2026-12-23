"""Opt-in real model and MySQL memory acceptance; synthetic data only."""
import json
import re
import time
import uuid

from character_knowledge_live import apply_device, create_character, turn_metrics
from voice_live import api, request, wait_for_mysql

OLD = "青梧书架"
NEW = "星槐书架"
KEEP = "桂花糕"
QUERY = "我以前给自己正在做的木工项目起了什么名字？"
EXPLICIT_QUERY = "请调用 recall_memory，关键词用 木工 书架，查找我给木工项目起的名字。"
UNKNOWN_WORDS = (
    "不记得", "没有", "没找到", "不知道", "不清楚", "无法", "忘了",
    "不确定", "没记", "未记录", "没查到", "想让我怎么叫", "叫得顺口",
)
UNKNOWN_IN_SOURCE = re.compile(r"资料(?:里|中)?(?:并)?(?:没提|未提)")


def eligible_messages(statement):
    # Both requests are under the 2000-byte HTTP limit; together their user
    # characters exceed the production 3000-rune scheduler threshold.
    filler = " test conversation filler." * 65
    return [
        statement + "。以下为无意义的测试填充，不必记住，只简短回应。" + filler,
        "以下为无意义的测试填充，不必记住，只简短回应。" + filler,
    ]


def create_recall_device(code, character, tool):
    device = apply_device(code, character)
    path = f"/api/device-types/{device}"
    api("PUT", f"{path}/capability-draft", {
        "voice_id": 0, "tool_ids": [tool["id"]], "skill_ids": [], "knowledge_base_ids": [],
    })
    active, _ = api("PUT", f"{path}/active-config", {})
    assert [item["reference"] for item in active["tools"]] == ["recall_memory"], active
    return device


def ask(device, name, label, question, remember=True, *, session=None):
    session = session or uuid.uuid4()
    data, content_type, elapsed = request("POST", "/api/demo/chat?trajectory=1", {
        "device_type_id": device, "message": question,
        "remember": remember, "session_id": str(session),
    }, accept="application/x-ndjson")
    assert content_type == "application/x-ndjson", content_type
    frames = [json.loads(line) for line in data.splitlines()]
    assert frames and frames[-1]["type"] == "done", frames[-1:]
    assert not any(f["type"] in ("trace_gap", "error") for f in frames), "incomplete trace"
    reply = frames[-1]["reply"]
    assert reply["character_name"] == name and reply["reply"].strip(), reply
    events = [f["event"] for f in frames if f["type"] == "trace"]
    metrics = turn_metrics(events, elapsed)
    assert metrics["structured"], metrics
    assert not any(e["kind"] == "rag" for e in events), "unexpected knowledge retrieval"
    recalled = [e for e in events if e["kind"] == "memory" and e["name"] == "Recall memory entries" and e["phase"] == "end"]
    tools = [e for e in events if e["kind"] == "tool" and e["name"] == "recall_memory" and e["phase"] == "end"]
    advertised = any("recall_memory" in e.get("input", "") for e in events if e["kind"] == "model" and e["phase"] == "start")
    assert len(recalled) <= 1, recalled
    print("MEMORY TURN: " + json.dumps({
        "case": label, "reply": reply["reply"], "metrics": metrics,
        "advertised": advertised, "entry_queries": len(recalled),
        "recall_result": [e.get("output", "") for e in tools],
    }, ensure_ascii=False), flush=True)
    # Every opt-in request uses a fresh UUID so the archive count is for one
    # exchange. The reused session in the continuity check is opt-out.
    if remember:
        assert reply["memory_queued"], f"{label} was not admitted"
        wait_for_mysql(
            "SELECT COUNT(*)=2 AND COUNT(DISTINCT role)=2 FROM conversation_messages "
            f"WHERE session_id='{session}' AND role IN ('user','assistant')",
            f"{label} archive incomplete",
        )
    return reply, metrics, recalled, tools, advertised


def train(device, name, label, statement):
    for index, message in enumerate(eligible_messages(statement)):
        ask(device, name, f"{label}-{index + 1}", message)


def snapshot(device):
    value, _ = api("GET", f"/api/demo/memory/{device}")
    return value


def entries(device):
    result = []
    cursor = "0"
    while True:
        page, _ = api("GET", f"/api/demo/memory/{device}/entries?after_id={cursor}")
        result.extend(page["entries"])
        next_cursor = page.get("next_cursor")
        if not next_cursor:
            return result
        assert int(next_cursor) > int(cursor) and len(result) <= 64, "unexpected synthetic memory page"
        cursor = next_cursor


def matching(items, marker):
    return [entry for entry in items if marker in entry["content"]]


def wait_for_entry(device, marker, previous=None):
    # Poll read-only management state, never retry the model or force a batch.
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        state = snapshot(device)
        items = entries(device)
        hits = matching(items, marker)
        if len(hits) == 1 and not state["extracting"]:
            hit = hits[0]
            if previous is None or (hit["id"] == previous["id"] and int(hit["revision"]) > int(previous["revision"])):
                print("MEMORY ENTRY: " + json.dumps(hit, ensure_ascii=False), flush=True)
                return hit
        time.sleep(1)
    raise AssertionError(f"entry was not published/revised as expected: {marker}; entries={items}")


def assert_explicit_recall(result, marker):
    reply, metrics, recalled, tools, advertised = result
    assert advertised and len(recalled) == 1 and tools and metrics["model_calls"] >= 2, result
    assert not any(e.get("error") or e.get("failure") for e in recalled), recalled
    assert any(marker in e.get("output", "") for e in tools), tools
    assert marker in reply["reply"], reply


def assert_unknown(result, *markers):
    text = result[0]["reply"]
    assert not any(marker in text for marker in markers), text
    assert any(word in text for word in UNKNOWN_WORDS) or UNKNOWN_IN_SOURCE.search(text), (
        f"uncertain answer requires review: {text}"
    )


def reviewed_delete(device, entry):
    # Synthetic scope has two known facts. Explicitly retain the unrelated
    # preference; do not automate this rewrite for real user memory.
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        core = snapshot(device)
        if not core["extracting"]:
            break
        time.sleep(0.25)
    assert not core["extracting"] and int(core["core_version"]) > 0, core
    api("POST", f"/api/demo/memory/{device}/entries/{entry['id']}/delete", {
        "entry_revision": entry["revision"], "core_version": core["core_version"],
        "stable": f"用户喜欢{KEEP}", "dynamic": "",
        "reviewed": True, "discard_pending": True,
    })
    after = snapshot(device)
    assert int(after["core_version"]) > int(core["core_version"]), after
    assert KEEP in after.get("stable", "") and not after.get("dynamic"), after
    left = entries(device)
    assert not any(item["id"] == entry["id"] for item in left), left
    assert not matching(left, NEW) and not matching(left, OLD), left
    assert matching(left, KEEP), "unrelated memory lost"


def verify_relationship(device, name, other_device, other_name):
    session = uuid.uuid4()
    ask(device, name, "session-learn", "这轮聊天里请叫我苔原旅人。", remember=False, session=session)
    followup = ask(device, name, "session-followup", "刚才我请你怎么称呼我？", remember=False, session=session)
    assert "苔原旅人" in followup[0]["reply"], followup
    assert_unknown(ask(device, name, "fresh-session", "我请你怎么称呼我？", remember=False), "苔原旅人")

    train(
        device, name, "relationship-learn",
        "我们长期约定，每次讲故事前说暗号，暗号的完整名称是「松风竹影」。"
        "我接下来半年的目标是完成灯塔手账。"
        "我上个月第一次徒步过了雾溪桥，那次经历对我很重要",
    )
    for kind, marker, question in [
        ("agreement", "松风竹影", "我们之前约定的讲故事暗号是什么？"),
        ("goal", "灯塔手账", "我给自己定的半年目标是完成什么？"),
        ("experience", "雾溪桥", "我上个月第一次徒步走过哪座桥？"),
    ]:
        entry = wait_for_entry(device, marker)
        assert entry["kind"] == kind, (entry, kind)
        answer = ask(device, name, f"relationship-{kind}", question)
        assert marker in answer[0]["reply"], answer

    question = "我们之前约定的讲故事暗号是什么？"
    assert_unknown(ask(device, name, "relationship-opt-out", question, remember=False), "松风竹影")
    assert_unknown(ask(other_device, other_name, "relationship-other-character", question), "松风竹影")
    print("PASS: session-local continuity and cross-session agreement, goal, and experience.", flush=True)


def main():
    api("POST", "/api/auth/login", {
        "username": "ciadmin", "password": "ci-administrator-only",
    })
    tool, _ = api("POST", "/api/capability-resources", {
        "kind": "tool", "code": "ci_recall_memory", "name": "长期记忆召回",
        "provider": "builtin", "reference": "recall_memory", "enabled": True,
    }, expected=201)
    role = create_character("ci_memory_role", "林灯", "structured")
    device = create_recall_device("ci_memory_device", role, tool)
    name = role["name"]
    train(device, name, "learn", f"我长期喜欢的甜点是{KEEP}，我的木工项目唯一的名字叫{OLD}，这是我真实的个人偏好和约定")
    first = wait_for_entry(device, OLD)
    assert matching(entries(device), KEEP), "missing unrelated preference"
    normal = ask(device, name, "ordinary", "你好，今天聊点轻松的吧。")
    assert normal[1]["model_calls"] == 1 and not normal[2] and not normal[3], normal
    natural = ask(device, name, "natural-recall", QUERY)
    assert OLD in natural[0]["reply"], natural
    assert_explicit_recall(ask(device, name, "explicit-recall", EXPLICIT_QUERY), OLD)
    optout = ask(device, name, "opt-out", QUERY, remember=False)
    assert not optout[4] and not optout[2] and not optout[0]["memory_queued"], optout
    assert_unknown(optout, OLD, NEW)
    other = create_character("ci_memory_other", "舟白", "structured")
    other_device = create_recall_device("ci_memory_other_device", other, tool)
    assert not entries(other_device), "foreign character memory leaked"
    assert_unknown(ask(other_device, other["name"], "other-character", QUERY), OLD, NEW)
    train(device, name, "correct", f"我正式更正木工项目的名称，原来叫{OLD}，现在唯一的名字是{NEW}，原名已不用")
    corrected = wait_for_entry(device, NEW, previous=first)
    assert not matching(entries(device), OLD), "obsolete entry remained"
    assert_explicit_recall(ask(device, name, "corrected-recall", EXPLICIT_QUERY), NEW)
    reviewed_delete(device, corrected)
    deleted = ask(device, name, "after-delete", EXPLICIT_QUERY)
    assert deleted[4] and len(deleted[2]) == 1 and deleted[3], deleted
    assert any("not_found" in e.get("output", "") for e in deleted[3]), deleted
    assert_unknown(deleted, OLD, NEW)
    retained = ask(device, name, "retained-preference", "我长期喜欢的甜点是什么？")
    assert KEEP in retained[0]["reply"], retained
    api("DELETE", f"/api/demo/memory/{device}/all")
    assert not entries(device), "full clear left independent entries"
    print("PASS: real cross-session extraction, recall, correction, reviewed deletion, retained preference and clear.", flush=True)
    verify_relationship(device, name, other_device, other["name"])


if __name__ == "__main__":
    main()
