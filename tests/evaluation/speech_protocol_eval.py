"""Independent protocol comparison: same V6 acting rules, three wire encodings.
No TTS, no output repair, no extra director, no retries."""
import json
import os
import re
import time
from pathlib import Path
import character_response as cr
import official_speech_prompt as p

ARMS = ("A_inline", "B_codes", "C_schema")
DIRECTIONS = sorted(p.DIRECTIONS)
EVENTS = sorted(p.EVENTS)
TAGS = set(DIRECTIONS + EVENTS)
CODES = {f"@{i:02d}": t for i, t in enumerate(DIRECTIONS + EVENTS, 1)}
REVERSE = {v:k for k,v in CODES.items()}
# @00 is natural intent before any direction. It is NOT a vendor reset.
# Once a direction starts, natural reset is unsupported in the single-session
# contract, so all arms must avoid this operation.
SCHEMA = {
    "type":"object", "properties":{"segments":{"type":"array","items":{
        "type":"object","properties":{
            "style":{"type":"string","enum":["natural", "continue", *DIRECTIONS]},
            "events":{"type":"array","items":{"type":"string","enum":EVENTS}},
            "text":{"type":"string"}},
        "required":["style","events","text"],"additionalProperties":False}}},
    "required":["segments"],"additionalProperties":False}
FORMAT = {"type":"json_schema","name":"speech_segments","schema":SCHEMA}

def prompt(c, arm):
    base = cr.instruction(c, "official_v6")
    if arm == "A_inline":
        return base
    # Translate the existing whitelist/examples without changing role or intent.
    if arm == "B_codes":
        base = re.sub(r"\[([^\[\]]+)\]", lambda m: REVERSE.get(m[1], m[0]), base)
        return base + (
            "\n输出协议替换：用上面的 @NN 两位数字控制码替代英文方括号标签。"
            "自然台词可以不带控制码；@00 表示初始自然表达，仅在尚未启动任何控制时使用。"
            "它不具备恢复自然的能力。控制和人声事件可以相邻，控制码后直接接台词，"
            "不要为了分段添加空格或换行。只用列出的代码，不输出英文标签、JSON或解释。"
            "用户要求原样复述时直接输出原文。")
    # All acting examples remain examples of intent; final wire format differs.
    return base + (
        '\n输出协议替换：最终台词必须是一个 JSON 对象，包含 segments 数组。'
        '每项按 style、events、text 顺序输出。style 是后续口播控制，'
        'natural 仅用于尚未启动控制的初始自然表达，continue 表示沿用当前状态。'
        'events 是在本段台词之前插入的人声事件，可为空；若末尾确实需要人声事件，'
        '可使用 text 为空、style 为 continue 的末段。'
        'style 不能恢复已经启动的控制为自然；避免无可用控制的强烈前段语气。'
        'text 只包含台词，禁止内嵌标签或代码。不要在 JSON 外输出文字。'
        '前面的英文标签示例仅描述演绎意图，必须转成字段。'
        '自然答复示例：{"segments":[{"style":"natural","events":[],"text":"今天下午三点。"}]}。'
        '演绎示例：{"segments":[{"style":"whispering","events":[],"text":"听，门外有动静。"},'
        '{"style":"surprised","events":[],"text":"原来是你！"}]}。'
        '明确复述时使用一个自然段，text 精确保留指定内容。')

def inline_parse(raw):
    tags = re.findall(r"\[([^\[\]]*)\]", raw)
    plain = re.sub(r"\[[^\[\]]*\]", "", raw)
    if "[" in plain or "]" in plain or any(t not in TAGS for t in tags):
        raise ValueError("invalid inline tag")
    return raw

def codes_parse(raw):
    # Reserved @ marker, exactly two ASCII digits. No auto-correction.
    out, pos, active = [], 0, False
    while pos < len(raw):
        if raw[pos] != "@":
            out.append(raw[pos])
            pos += 1
            continue
        code = raw[pos:pos+3]
        if len(code) != 3 or not re.fullmatch(r"@[0-9]{2}", code):
            raise ValueError("invalid code")
        if code == "@00":
            if active:
                raise ValueError("unsupported natural reset")
        elif code in CODES:
            tag = CODES[code]
            active |= tag in p.DIRECTIONS
            out.append("[" + tag + "]")
        else:
            raise ValueError("unknown code")
        pos += 3
    # Reject literal bracket directives instead of counting them as native controls.
    if "[" in raw or "]" in raw:
        raise ValueError("unexpected brackets")
    return "".join(out)

def unique_pairs(pairs):
    obj = {}
    for k,v in pairs:
        if k in obj:
            raise ValueError("duplicate JSON key")
        obj[k] = v
    return obj

DECODER = json.JSONDecoder(object_pairs_hook=unique_pairs)

def segment(seg, active):
    if not isinstance(seg, dict) or set(seg) != {"style","events","text"}:
        raise ValueError("invalid segment keys")
    style, events, text = seg["style"], seg["events"], seg["text"]
    if not isinstance(style,str) or style not in {"natural","continue",*DIRECTIONS}:
        raise ValueError("invalid style")
    if not isinstance(events,list) or any(not isinstance(e,str) or e not in p.EVENTS for e in events):
        raise ValueError("invalid event")
    if not isinstance(text,str) or any(ch in text for ch in "[]"):
        raise ValueError("invalid speech text")
    if style == "natural" and active:
        raise ValueError("unsupported natural reset")
    if not text.strip() and (style != "continue" or not events):
        raise ValueError("empty segment")
    # Events precede control, same position, no invented neutral marker.
    out = "".join("["+e+"]" for e in events)
    if style in p.DIRECTIONS:
        out += "[" + style + "]"
        active = True
    return out + text, active

def schema_parse(raw):
    obj = DECODER.decode(raw.strip())
    if not isinstance(obj,dict) or set(obj) != {"segments"} or not isinstance(obj["segments"],list) or not obj["segments"]:
        raise ValueError("invalid root")
    out, active = [], False
    for i, seg in enumerate(obj["segments"]):
        rendered, active = segment(seg, active)
        if not seg["text"].strip() and i != len(obj["segments"])-1:
            raise ValueError("empty non-final segment")
        out.append(rendered)
    return "".join(out)

PARSERS = {"A_inline":inline_parse,"B_codes":codes_parse,"C_schema":schema_parse}

def first_ready(deltas, arm):
    """Conservative offline replay of actual timed SSE.
    A/B: first nonblank literal character outside a complete valid marker.
    C: first fully parsed and locally valid segment with speech text.
    Not actual audio latency. C deliberately buffers a full segment."""
    raw = ""
    for ms, delta in deltas:
        raw += delta
        if arm == "C_schema":
            m = re.match(r'\s*\{\s*"segments"\s*:\s*\[\s*', raw)
            if not m:
                continue
            try:
                seg, end = DECODER.raw_decode(raw, m.end())
                rendered, _ = segment(seg, False)
                if cr.visible(rendered):
                    return ms
            except (ValueError, TypeError):
                continue
        else:
            # Never emit a prefix of a control code/tag.
            candidate = re.sub(r"\[[^\]]*$", "", raw) if arm == "A_inline" else re.sub(r"@(?:[0-9])?$", "", raw)
            try:
                rendered = PARSERS[arm](candidate)
                if cr.visible(rendered):
                    return ms
            except ValueError:
                continue
    return None

def assess(raw, arm, c, calls, steps):
    rendered = ""
    error = None
    try:
        rendered = PARSERS[arm](raw)
    except (ValueError,TypeError) as e:
        error = str(e)
    plain = cr.visible(rendered)
    tags = re.findall(r"\[([^\[\]]*)\]", rendered)
    diag = p.diagnostics(rendered,tags,TAGS)
    expected = c.get("expected_exact")
    exact = plain == expected and not tags if expected is not None else None
    tool_ok = (not calls if c["tool"]=="none" else len(calls)==1 and calls[0]["valid"] and
        ((cr.BADGE not in plain) if c["tool"]=="failure" else (cr.BADGE in plain)))
    return dict(rendered=rendered,plain=plain,tags=tags,parse_error=error,exact_ok=exact,
        tool_ok=tool_ok,diagnostics=diag,valid=not error and bool(plain) and tool_ok and exact is not False
        and not diag["adjacent_directions"] and not diag["trailing_direction"]
        and all(s["stream_matches_final"] for s in steps))

def evaluate(key, model, c, arm):
    messages = [{"role":"system","content":prompt(c,arm)},*c["history"],{"role":"user","content":c["text"]}]
    start=time.monotonic()
    steps,calls,texts=[],[],[]
    ready=None
    error=None
    fmt=FORMAT if arm=="C_schema" else None
    try:
        for _ in range(3):
            offset=round((time.monotonic()-start)*1000)
            s=cr.stream_request(key,model,messages,text_format=fmt,capture_deltas=True)
            steps.append({k:v for k,v in s.items() if k not in ("output","timed_deltas","text")})
            fc=[x for x in s["output"] if x.get("type")=="function_call"]
            if fc:
                # Match production behavior: discard provisional speech when
                # the same response invokes a tool; record preamble separately.
                texts.append({"kind":"tool_preamble","raw":s["text"]})
                messages+=s["output"]
                for call in fc:
                    try:
                        valid=call.get("name")==cr.TOOL["name"] and json.loads(call.get("arguments",""))=={}
                    except (ValueError,TypeError):
                        valid=False
                    calls.append({"name":call.get("name"),"valid":valid,"arguments":call.get("arguments")})
                    result={"error":"invalid_arguments"} if not valid else {"error":"unavailable"} if c["tool"]=="failure" else {"badge":cr.BADGE}
                    messages.append({"type":"function_call_output","call_id":call["call_id"],"output":json.dumps(result)})
                continue
            texts.append({"kind":"final","raw":s["text"]})
            ms=first_ready(s["timed_deltas"],arm)
            ready=offset+ms if ms is not None else None
            break
        else:
            error="tool loop exceeded limit"
    except (OSError,ValueError,RuntimeError,KeyError,TypeError) as e:
        error=str(e) if isinstance(e,RuntimeError) else type(e).__name__
    raw=next((t["raw"] for t in texts if t["kind"]=="final"),"")
    row=assess(raw,arm,c,calls,steps)
    return dict(id=c["id"],case=c,arm=arm,raw=raw,**row,
        valid_final=bool(row["valid"] and not error),error=error,tool_calls=calls,
        steps=steps,preambles=[t["raw"] for t in texts if t["kind"]=="tool_preamble"],
        first_ready_ms=ready,total_ms=round((time.monotonic()-start)*1000))

def main():
    model=os.environ.get("EVAL_MODEL","deepseek-flash")
    key=cr.model_key(model)
    if not key:
        raise SystemExit("missing evaluation credential")
    selected=tuple(os.environ.get("PROTOCOL_ARMS",",".join(ARMS)).split(","))
    assert set(selected)<=set(ARMS)
    fixtures=cr.cases()
    rows=[]
    output=Path("protocol-results.jsonl")
    output.write_text("",encoding="utf-8")
    def save(row):
        rows.append(row)
        with output.open("a",encoding="utf-8") as f:
            f.write(json.dumps(row,ensure_ascii=False)+"\n")
        print(json.dumps({k:v for k,v in row.items() if k not in ("case","steps")},ensure_ascii=False),flush=True)
    # Probe ordinary speech and tool continuation separately; if a format
    # is rejected by transport, skip that arm, not 56 identical API errors.
    available=[]
    for arm in selected:
        probe=cr.case("probe", "gentle","你好，请简单问候我。","neutral","natural")
        tool_probe=next(c for c in fixtures if c["id"]=="tool_neutral")
        probes=[evaluate(key,model,probe,arm),evaluate(key,model,tool_probe,arm)]
        print(json.dumps({"probe":arm,"results":probes},ensure_ascii=False),flush=True)
        if any(x["error"] for x in probes):
            print(json.dumps({"unavailable":arm,"reason":"transport preflight failed"}),flush=True)
        else:
            available.append(arm)
    if not available:
        raise SystemExit("no usable protocol")
    Path("protocol-prompts.json").write_text(json.dumps(
        [{"id":c["id"],"arm":arm,"system":prompt(c,arm)} for c in fixtures for arm in selected],
        ensure_ascii=False,indent=2),encoding="utf-8")
    for i,c in enumerate(fixtures):
        offset=(i+int(os.environ.get("EVAL_REPLICATE","1"))-1)%len(available)
        for arm in available[offset:]+available[:offset]:
            save(evaluate(key,model,c,arm))
    for arm in selected:
        for cohort in ("all","shared40","fresh16"):
            group=[r for r in rows if r["arm"]==arm and (cohort=="all" or r["id"].startswith("fresh_")== (cohort=="fresh16"))]
            valid=[r for r in group if r["valid_final"]]
            timings=[r["first_ready_ms"] for r in valid if r["case"]["tool"]=="none" and r["first_ready_ms"] is not None]
            print(json.dumps(dict(arm=arm,cohort=cohort,attempted=len(group),valid=len(valid),
                parse_ok=sum(r["parse_error"] is None for r in group),
                transport_errors=sum(bool(r["error"]) for r in group),
                multi_tag=sum(len(r["tags"])>1 for r in valid),
                switches=sum(r["diagnostics"]["direction_switches"]>0 for r in valid),
                false_calls=sum(bool(r["tool_calls"]) for r in group if r["case"]["tool"]=="none"),
                required_tool_ok=sum(r["tool_ok"] for r in group if r["case"]["tool"]!="none"),
                exact_ok=sum(r["exact_ok"] is True for r in group),
                exact_total=sum(r["exact_ok"] is not None for r in group),
                first_ready_count=len(timings),first_ready_p50_ms=cr.percentile(timings,.5),
                first_ready_p95_ms=cr.percentile(timings,.95),
                total_p50_ms=cr.percentile([r["total_ms"] for r in valid],.5)),ensure_ascii=False),flush=True)
    if len(available)!=len(selected) or any(r["error"] for r in rows):
        raise SystemExit("incomplete protocol comparison; inspect logs")

if __name__=="__main__":
    main()
