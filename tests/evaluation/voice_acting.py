"""Fixed-text voice acting experiments and two-stage director probe; evaluation only."""
import json
import os
import re
from pathlib import Path

import character_response as cr

SCRIPTS = [
    ("victory", "惊讶、庆祝、关心，语气自然转折",
     "什么？你真的打过了！我就知道你能行！不过，你也太拼了，快去休息一下吧。",
     "[surprised]什么？你真的打过了！[excited]我就知道你能行！不过，你也太拼了，快去休息一下吧。"),
    ("suspense", "悬念、揭晓、庆祝",
     "等等，先别看！我数到三，一、二、三！看，你的礼物到了！",
     "[whispering]等等，先别看！我数到三，一、二、三！[excited]看，你的礼物到了！"),
    ("story", "从紧张到释然",
     "门外突然传来一阵脚步声。糟了，他回来了！咦，原来是那只小猫。吓我一跳！",
     "门外突然传来一阵脚步声。[nervous]糟了，他回来了！[surprised]咦，原来是那只小猫。[laughs]吓我一跳！"),
    ("joke", "铺垫自然，包袱之后适度发笑",
     "你知道企鹅为什么不怕冷吗？因为它出门就穿着燕尾服呀！",
     "你知道企鹅为什么不怕冷吗？因为它出门就穿着燕尾服呀！[chuckles]"),
    ("comfort", "克制、关心，不必悲伤模仿",
     "今天确实很不容易。要是不想说话也没关系，我陪你待一会儿。",
     "今天确实很不容易。要是不想说话也没关系，我陪你待一会儿。"),
    ("argument", "调侃转认真",
     "哎呀，谁说我输了？好吧，这次算你厉害。不过认真说，你刚才那一步确实很漂亮。",
     "[surprised]哎呀，谁说我输了？[chuckles]好吧，这次算你厉害。不过认真说，你刚才那一步确实很漂亮。"),
    ("secret", "适当耳语",
     "嘘，先别出声。我们偷偷把礼物放在门口，等他自己发现。",
     "[whispering]嘘，先别出声。我们偷偷把礼物放在门口，等他自己发现。"),
    ("neutral", "普通说明自然清楚，不强行添加情绪",
     "一小时有六十分钟，一分钟有六十秒。", "一小时有六十分钟，一分钟有六十秒。"),
]
SCHEMA = {"type": "object", "properties": {"segments": {"type": "array", "items": {
    "type": "object", "properties": {"tag": {"type": "string", "enum": ["plain", *sorted(cr.TAGS)]},
                                      "text": {"type": "string"}},
    "required": ["tag", "text"], "additionalProperties": False}}},
    "required": ["segments"], "additionalProperties": False}


def structured_format(model):
    if model == "deepseek-v4-pro":
        return {"type": "json_schema", "name": "speech_segments", "schema": SCHEMA}
    if model.startswith("qwen3.8") or model == "glm-5.3":
        return {"type": "json_schema", "json_schema": {"name": "speech_segments", "schema": SCHEMA, "strict": True}}
    if model.startswith("kimi-"):
        return {"type": "json_object"}
    return None  # not documented for this model; don't fake enforcement


def legal(text):
    tags = re.findall(r"\[([^\[\]]*)\]", text)
    stripped = re.sub(r"\[[^\[\]]*\]", "", text)
    return all(t in cr.TAGS for t in tags) and "[" not in stripped and "]" not in stripped


def plain(text):
    return re.sub(r"\[[^\[\]]*\]", "", text)


def render(raw):
    obj = json.loads(raw)
    if not isinstance(obj, dict) or set(obj) != {"segments"} or not isinstance(obj["segments"], list) or not obj["segments"]:
        raise ValueError("invalid segments")
    chunks = []
    for seg in obj["segments"]:
        if not isinstance(seg, dict) or set(seg) != {"tag", "text"} or seg["tag"] not in cr.TAGS | {"plain"} or not isinstance(seg["text"], str):
            raise ValueError("invalid segment")
        if "[" in seg["text"] or "]" in seg["text"]:
            raise ValueError("bracket in segment text")
        chunks.append(("" if seg["tag"] == "plain" else "[" + seg["tag"] + "]") + seg["text"])
    return "".join(chunks)


def annotate(key, model, id_, text, cue, arm):
    fmt = structured_format(model) if arm == "B_structured" else None
    row = dict(id=id_, arm=arm, source=text, cue=cue, model=model, valid=False)
    if arm == "B_structured" and fmt is None:
        return {**row, "skipped": "native structured format not documented"}
    instruction = (
        "你是语音导演。为给定台词添加合适的实际语音演绎指令。"
        "考虑听者听到的效果：语气、情绪起伏、停顿、重音与节奏。"
        "这些是音频控制标签，不是用户情绪的分类。不要强行追求标签数量。"
        "台词每一个字、标点和空格必须原样保留，只能插入标签；不要输出解释。"
        "只允许如下完整标签：" + " ".join("[" + t + "]" for t in sorted(cr.TAGS)) +
        "。笑声是真实笑声。无合适标签则自然朗读。"
    )
    if arm == "D_sparse":
        instruction += "主要依靠台词本身的韵律；只有自然朗读难以表现的必要声音效果才加标签。"
    if fmt is not None:
        instruction += "输出 JSON 对象，segments 数组每项包含 tag 和 text，tag 为不带括号的允许标签或 plain。连接 text 必须与原台词完全相同。"
    try:
        step = cr.stream_request(key, model, [{"role": "system", "content": instruction},
                                 {"role": "user", "content": "演绎意图：" + cue + "\n台词：" + text}],
                                 tools=False, text_format=fmt)
        raw = step["text"]
        row.update(raw=raw, elapsed_ms=step["elapsed_ms"], first_output_ms=step["first_text_ms"],
                   stream_matches_final=step["stream_matches_final"], format=fmt["type"] if fmt else "inline")
        tagged = render(raw) if fmt else raw
        row.update(tagged=tagged, text_preserved=plain(tagged) == text, tags_legal=legal(tagged),
                   valid=plain(tagged) == text and legal(tagged) and step["stream_matches_final"])
    except (OSError, ValueError, RuntimeError, KeyError, TypeError) as exc:
        row["error"] = str(exc) if isinstance(exc, RuntimeError) else type(exc).__name__
    return row


def main():
    model = os.environ["EVAL_MODEL"]
    key = cr.model_key(model)
    if not key:
        raise SystemExit("missing model credential")
    output = Path("acting-results.jsonl")
    rows = []
    def save(row):
        rows.append(row)
        with output.open("a", encoding="utf-8") as f:
            f.write(json.dumps(row, ensure_ascii=False) + "\n")
        print(json.dumps(row, ensure_ascii=False), flush=True)
    output.write_text("", encoding="utf-8")
    for i, (id_, cue, text, human) in enumerate(SCRIPTS):
        arms = ("A_inline", "B_structured", "D_sparse")
        for arm in arms[i % 3:] + arms[:i % 3]:
            save(annotate(key, model, id_, text, cue, arm))
    # C: actual two-call pipeline, not re-tagging an already tagged answer.
    for c in [x for x in cr.cases() if x["id"] in ("victory_cost", "grief", "mixed", "joke")]:
        generated = cr.evaluate(key, model, c, "perception")
        text = generated["reply"]
        if generated["error"] or not text.strip() or not generated["tool_ok"] or not generated["tags_legal"]:
            save(dict(id=c["id"], arm="C_director", valid=False, error="invalid plain generation", source=text))
            continue
        row = annotate(key, model, c["id"], text, c["criterion"], "C_director")
        row["generation_ms"] = generated["total_ms"]
        if "elapsed_ms" in row:
            row["two_call_ms"] = row["generation_ms"] + row["elapsed_ms"]
        save(row)
    for arm in ("A_inline", "B_structured", "C_director", "D_sparse"):
        group = [r for r in rows if r["arm"] == arm]
        print(json.dumps(dict(arm=arm, cases=len(group), valid=sum(r["valid"] for r in group),
                              skipped=sum("skipped" in r for r in group), errors=sum("error" in r for r in group))), flush=True)


if __name__ == "__main__":
    main()
