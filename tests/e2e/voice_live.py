"""Paid, real-provider acceptance against a disposable PersonaOS CI database."""

import argparse
import base64
import http.cookiejar
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import re
import subprocess
import tempfile
import threading
import time
import unicodedata
import urllib.error
import urllib.request
import uuid
from pathlib import Path

BASE = "http://127.0.0.1:9322"
SAMPLE = "我最喜欢的颜色是紫色。"
COOKIE_JAR = http.cookiejar.CookieJar()
CLIENT = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(COOKIE_JAR))


def request(method, path, payload=None, *, media_type="application/json",
            accept="application/json", expected=200):
    headers = {"Accept": accept}
    if payload is not None:
        headers["Content-Type"] = media_type
        if isinstance(payload, dict):
            payload = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    token = next((cookie.value for cookie in COOKIE_JAR
                  if cookie.name == "csrf_token"), None)
    if token:
        headers["X-CSRF-Token"] = token
    req = urllib.request.Request(BASE + path, data=payload, headers=headers, method=method)
    start = time.monotonic()
    try:
        with CLIENT.open(req, timeout=60) as response:
            assert response.status == expected, (path, response.status, expected)
            data = response.read()
            content_type = response.headers.get_content_type()
    except urllib.error.HTTPError as exc:
        with exc:
            if exc.code != expected:
                # The request ID is enough to correlate server diagnostics.
                raise RuntimeError(f"{method} {path}: HTTP {exc.code}, "
                                   f"request_id={exc.headers.get('X-Request-ID', '')}") from None
            data = exc.read()
            content_type = exc.headers.get_content_type()
    elapsed_ms = round((time.monotonic() - start) * 1000)
    return data, content_type, elapsed_ms


def api(method, path, payload=None, expected=200):
    data, content_type, elapsed = request(method, path, payload, expected=expected)
    assert content_type == "application/json", (path, content_type)
    envelope = json.loads(data)
    assert envelope["code"] == 100001, (path, envelope["code"])
    # Successful commands may omit data; query callers still validate their payload.
    return envelope.get("data"), elapsed


def synthesize(device_id, text, output):
    data, content_type, elapsed = request(
        "POST", "/api/demo/tts", {"device_type_id": device_id, "text": text},
        accept="audio/ogg",
    )
    assert content_type == "audio/ogg", content_type
    verify_audio(data, output)
    return data, elapsed


def verify_audio(data, output):
    assert data.startswith(b"OggS") and b"OpusHead" in data[:1024]
    output.write_bytes(data)
    probe = subprocess.check_output([
        "ffprobe", "-v", "error", "-show_streams", "-of", "json", str(output),
    ], timeout=15)
    streams = json.loads(probe)["streams"]
    assert len(streams) == 1 and streams[0]["codec_name"] == "opus", streams
    # Decode the whole response, not only its container header.
    pcm = subprocess.check_output([
        "ffmpeg", "-v", "error", "-xerror", "-i", str(output),
        "-ac", "1", "-ar", "16000", "-f", "s16le", "pipe:1",
    ], timeout=15)
    assert len(pcm) >= 3200, "decoded TTS audio is empty or too short"



def live_asr(fixture):
    # Remux to short Ogg pages without re-encoding. Replay those pages at their
    # granule clock on the client, rather than pacing an already uploaded file
    # on the server. The HTTP iterable is sent with chunked transfer encoding.
    ogg = subprocess.check_output([
        "ffmpeg", "-v", "error", "-f", "ogg", "-i", "pipe:0",
        "-c:a", "copy", "-page_duration", "20000", "-f", "ogg", "pipe:1",
    ], input=fixture, timeout=15)
    finished = None

    def pages():
        nonlocal finished
        start = time.monotonic()
        pos = 0
        while pos < len(ogg):
            assert ogg[pos:pos + 4] == b"OggS"
            count = ogg[pos + 26]
            end = pos + 27 + count + sum(ogg[pos + 27:pos + 27 + count])
            granule = int.from_bytes(ogg[pos + 6:pos + 14], "little")
            if granule != (1 << 64) - 1:
                time.sleep(max(0, start + granule / 48000 - time.monotonic()))
            yield ogg[pos:end]
            pos = end
        finished = time.monotonic()

    data, content_type, total_ms = request(
        "POST", "/api/demo/asr", pages(), media_type="audio/ogg;codecs=opus",
    )
    assert finished is not None
    tail_ms = round((time.monotonic() - finished) * 1000)
    assert content_type == "application/json"
    result = json.loads(data)
    assert result["code"] == 100001
    return result["data"]["text"], total_ms, tail_ms


def complete_opus_audio(data):
    """Require a complete audio page beyond pre-skip, not just Ogg headers."""
    pos = 0
    pre_skip = None
    while pos + 27 <= len(data):
        assert data[pos:pos + 4] == b"OggS"
        count = data[pos + 26]
        table_end = pos + 27 + count
        if table_end > len(data):
            break
        end = table_end + sum(data[pos + 27:table_end])
        if end > len(data):
            break
        body = data[table_end:end]
        if body.startswith(b"OpusHead"):
            assert len(body) >= 19
            pre_skip = int.from_bytes(body[10:12], "little")
        granule = int.from_bytes(data[pos + 6:pos + 14], "little")
        if pre_skip is not None and pre_skip < granule < (1 << 64) - 1:
            return True
        pos = end
    return False


def mentions_fixture_badge(text):
    # A spoken reply may separate the letters or spell each digit in Mandarin.
    normalized = unicodedata.normalize("NFKC", text).translate(
        str.maketrans("零〇一二三四五六七八九", "00123456789")
    )
    return bool(re.search(r"(?<![A-Z0-9])H\s*T\s*(?:[-–—]|杠|横杠|连字符|短横线)?\s*8\s*3\s*9\s*6(?![A-Z0-9])",
                          normalized, re.IGNORECASE | re.ASCII))


def verify_tool_feedback(mode, traces, early_audio, reply):
    tool = [item for item in traces
            if item["kind"] == "tool" and item["name"] == "query_device_badge"]
    starts = [item for item in tool if item["phase"] == "start"]
    ends = [item for item in tool if item["phase"] == "end"]
    if not (1 <= len(starts) == len(ends) <= 2):
        # Preserve enough evidence to distinguish missing tools in the
        # request, model refusal to call, and incomplete tool execution.
        # These traces and replies belong only to this synthetic fixture.
        diagnostics = {
            "mode": mode,
            "model": [item for item in traces if item["kind"] == "model"
                      and item["phase"] in ("start", "end")],
            "tools": [item for item in traces if item["kind"] in ("tool", "tool_policy")],
            "reply": reply["reply"],
        }
        raise AssertionError("tool execution mismatch: " +
                             json.dumps(diagnostics, ensure_ascii=False))
    assert [item["id"] for item in starts] == [item["id"] for item in ends], tool
    # A single schema correction before actual execution is not a retry.
    # No additional invocation is allowed after the accepted call.
    for item in ends[:-1]:
        assert json.loads(item.get("output", "")).get("error") == "invalid_arguments", tool
    result = json.loads(ends[-1].get("output", ""))
    assert result.get("error") != "invalid_arguments", tool
    if mode == "failure":
        assert result.get("error") == "unavailable", result
    else:
        assert result.get("badge") == "HT-8396", result
    submitted = [item for item in traces if item["kind"] == "audio"
                 and item["name"] == "TTS submitted text" and item["phase"] == "end"]
    assert len(submitted) == 1, submitted
    spoken = submitted[0].get("output", "")
    assert not reply["reply"].startswith("我查查。"), reply
    if mode == "fast":
        # The local tool is fast, but the real model may take longer than
        # the feedback threshold to produce the final answer.
        assert spoken.count("我查查。") <= 1, spoken
        assert mentions_fixture_badge(reply["reply"]), reply
    else:
        # A model may already have emitted its own waiting phrase before
        # the tool starts. The feedback gate deliberately avoids duplicating it.
        # Require playable audio before completion in either case.
        fixed_wait = spoken.startswith("我查查。") and spoken.count("我查查。") == 1
        model_wait = (spoken.count("我查查。") == 0 and
                      spoken.startswith(("我帮你查", "我来帮你查", "我来查", "让我查", "我查一下")))
        assert fixed_wait or model_wait, {
            "spoken": spoken, "tools": tool,
            "policy": [item for item in traces if item["kind"] == "tool_policy"],
        }
        assert complete_opus_audio(early_audio), {
            "error": "No playable Opus page received before tool completion",
            "tools": tool, "spoken": spoken,
        }
        if mode == "slow":
            assert mentions_fixture_badge(reply["reply"]), reply
        else:
            assert not mentions_fixture_badge(reply["reply"]), reply
    print(f"PASS: live tool feedback ({mode}); tool duration: "
          f"{ends[-1]['time_ms'] - starts[-1]['time_ms']} ms; "
          f"parameter corrections: {len(ends) - 1}; "
          f"pre-result playable page: {complete_opus_audio(early_audio)}", flush=True)


def stream_reply(payload, output, *, tool_feedback=None, expect_no_tools=False):
    token = next(cookie.value for cookie in COOKIE_JAR if cookie.name == "csrf_token")
    req = urllib.request.Request(
        BASE + "/api/demo/chat?trajectory=1&voice=1", method="POST",
        data=json.dumps(payload, ensure_ascii=False).encode("utf-8"),
        headers={"Accept": "application/x-ndjson", "Content-Type": "application/json",
                 "X-CSRF-Token": token},
    )
    start = time.monotonic()
    first_ms = None
    first_playable_ms = None
    audio = bytearray()
    reply = None
    preview = False
    traces = []
    early_audio = b""
    with CLIENT.open(req, timeout=60) as response:
        assert response.headers.get_content_type() == "application/x-ndjson"
        for line in response:
            event = json.loads(line)
            assert reply is None, "data after completion"
            if event["type"] == "audio":
                assert event["mime"] == "audio/ogg"
                chunk = base64.b64decode(event["audio"], validate=True)
                assert chunk
                if first_ms is None:
                    first_ms = round((time.monotonic() - start) * 1000)
                audio.extend(chunk)
                if first_playable_ms is None and complete_opus_audio(audio):
                    first_playable_ms = round((time.monotonic() - start) * 1000)
            elif event["type"] == "reply_preview":
                assert event["text"].strip()
                preview = True
            elif event["type"] == "trace":
                trace = event["event"]
                traces.append(trace)
                if (tool_feedback and trace["kind"] == "tool"
                        and trace["name"] == "query_device_badge" and trace["phase"] == "end"):
                    early_audio = bytes(audio)
            elif event["type"] == "done":
                reply = event["reply"]
            elif event["type"] == "error":
                raise AssertionError("voice stream failure: " +
                                     json.dumps(event.get("error", {}), ensure_ascii=False))
            else:
                raise AssertionError("unexpected voice event: " + event["type"])
    elapsed = round((time.monotonic() - start) * 1000)
    assert first_ms is not None and first_playable_ms is not None and reply and reply["reply"].strip(), {
        "error": "incomplete voice stream", "first_bytes_ms": first_ms,
        "first_playable_ms": first_playable_ms, "audio_bytes": len(audio),
        "received_done": reply is not None,
        "stages": [{k: t[k] for k in ("kind", "name", "phase", "failure", "finish_reason") if k in t}
                   for t in traces],
    }
    assert preview, "streaming assistant text not observed"
    assert any(item["kind"] == "model" and item["phase"] == "first_output" for item in traces), traces
    assert any(item["kind"] == "audio" and item["phase"] == "first_output" for item in traces), traces
    batch, _ = api("GET", f"/api/demo/sessions/{payload['session_id']}/events?after=0")
    events = batch["events"]
    assert not batch["gap"] and events[0]["type"] == "turn_start", batch
    assert any(item["type"] == "reply_preview" for item in events), events
    assert events[-1]["type"] == "turn_done" and events[-1]["reply"] == reply, events[-1]
    verify_audio(audio, output)
    if tool_feedback:
        verify_tool_feedback(tool_feedback, traces, early_audio, reply)
    if expect_no_tools:
        assert not any(item["kind"] == "tool" for item in traces), traces
    models = [item for item in traces if item["kind"] == "model" and item["phase"] == "end"]
    configured = json.loads(os.environ.get("PERSONAOS_LLM_EXTRA_FIELDS") or "{}")
    if configured.get("reasoning", {}).get("effort") == "none":
        starts = [item for item in traces if item["kind"] == "model" and item["phase"] == "start"]
        assert starts and all("Configured reasoning.effort: none" in item.get("input", "")
                              for item in starts), starts
        print("PASS: non-thinking configuration observed on every model request", flush=True)
    print(f"Voice metrics: first bytes={first_ms} ms; first playable page={first_playable_ms} ms; "
          f"total={elapsed} ms; model calls={len(models)}; "
          f"finish reasons={[item.get('finish_reason') for item in models]}", flush=True)
    return reply, first_playable_ms, elapsed


def live_voice_interrupt(device_id, directory):
    session = str(uuid.uuid4())
    payload = {
        "device_type_id": device_id, "session_id": session,
        "message": "我的设备专属徽章编号是多少？", "history": [],
    }
    token = next(cookie.value for cookie in COOKIE_JAR if cookie.name == "csrf_token")
    req = urllib.request.Request(
        BASE + "/api/demo/chat?trajectory=1&voice=1", method="POST",
        data=json.dumps(payload, ensure_ascii=False).encode("utf-8"),
        headers={"Accept": "application/x-ndjson", "Content-Type": "application/json",
                 "X-CSRF-Token": token},
    )
    audio = bytearray()
    interrupted = False
    terminal = None
    with CLIENT.open(req, timeout=60) as response:
        assert response.headers.get_content_type() == "application/x-ndjson"
        for line in response:
            event = json.loads(line)
            if event["type"] == "audio" and not interrupted:
                audio.extend(base64.b64decode(event["audio"], validate=True))
                if complete_opus_audio(audio):
                    # Keep the original response open: exercise server-side
                    # cancellation rather than relying on client disconnect.
                    stopped, elapsed = api("POST", f"/api/demo/sessions/{session}/interrupt", {})
                    assert stopped["stopped"], stopped
                    interrupted = True
                    print(f"Voice interrupt acknowledged: {elapsed} ms", flush=True)
            elif event["type"] in ("done", "error"):
                assert terminal is None, event
                terminal = event["type"]
    assert interrupted and terminal == "error", (interrupted, terminal)
    batch, _ = api("GET", f"/api/demo/sessions/{session}/events?after=0")
    events = batch["events"]
    assert not batch["gap"] and events[0]["type"] == "turn_start", batch
    assert events[-1]["type"] == "turn_error", events[-1]
    assert not any(item["type"] == "turn_done" for item in events), events
    old_turn = events[-1]["turn"]
    cursor = events[-1]["sequence"]
    stream_reply({
        "device_type_id": device_id, "session_id": session,
        "message": "你好呀！", "history": [],
    }, directory / "after-interrupt.ogg", expect_no_tools=True)
    following, _ = api("GET", f"/api/demo/sessions/{session}/events?after={cursor}")
    assert not following["gap"], following
    assert following["events"][0]["type"] == "turn_start", following
    assert following["events"][-1]["type"] == "turn_done", following
    assert all(item["turn"] == old_turn + 1 for item in following["events"]), following
    print("PASS: interrupt after playable audio; old turn canceled and same session resumed",
          flush=True)


def live_tool_feedback(device_id):
    # One deterministic local HTTP dependency; only Eino and TTS use real providers.
    # 2.5 seconds is above the feedback threshold and below the 3-second tool timeout.
    class BadgeHandler(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path != "/badge.json":
                self.send_error(404)
                return
            with self.server.call_lock:
                self.server.calls += 1
            mode = self.server.mode
            if mode != "fast":
                time.sleep(2.5)
            body = b'{"badge":"HT-8396"}' if mode != "failure" else b'{}'
            self.send_response(503 if mode == "failure" else 200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            try:
                self.wfile.write(body)
            except (BrokenPipeError, ConnectionResetError):
                # Expected when the interruption probe cancels the HTTP tool.
                if mode != "interrupt":
                    raise

        def log_message(self, *_args):
            pass

    with ThreadingHTTPServer(("127.0.0.1", 9323), BadgeHandler) as server:
        server.mode = "fast"
        server.calls = 0
        server.call_lock = threading.Lock()
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            with tempfile.TemporaryDirectory(prefix="personaos-tool-voice-") as directory:
                stream_reply({
                    "device_type_id": device_id, "message": "你好呀！",
                    "history": [], "session_id": str(uuid.uuid4()),
                }, Path(directory) / "greeting.ogg", expect_no_tools=True)
                assert server.calls == 0, server.calls
                print("PASS: ordinary conversation with an enabled tool does not invoke it", flush=True)
                for mode in ("fast", "slow", "failure"):
                    session = str(uuid.uuid4())
                    server.mode = mode
                    with server.call_lock:
                        before = server.calls
                    _, first_ms, total_ms = stream_reply({
                        "device_type_id": device_id,
                        "message": "我的设备专属徽章编号是多少？",
                        "history": [], "session_id": session,
                    }, Path(directory) / f"{mode}.ogg", tool_feedback=mode)
                    with server.call_lock:
                        assert server.calls - before == 1, (mode, server.calls - before)
                    print(f"Tool voice {mode}: first playable page {first_ms} ms; total {total_ms} ms", flush=True)
                # The failure case above is the first turn of this session.
                # Recover in the same session; client history is not authoritative.
                server.mode = "fast"
                with server.call_lock:
                    before = server.calls
                stream_reply({
                    "device_type_id": device_id,
                    "message": "那现在呢？",
                    "history": [], "session_id": session,
                }, Path(directory) / "after-tool-failure.ogg", tool_feedback="fast")
                with server.call_lock:
                    assert server.calls - before == 1, server.calls - before
                batch, _ = api("GET", f"/api/demo/sessions/{session}/events?after=0")
                events = batch["events"]
                assert not batch["gap"], batch
                starts = [item for item in events if item["type"] == "turn_start"]
                assert [item["turn"] for item in starts] == [1, 2], starts
                model_starts = [item["trace"] for item in events if item["turn"] == 2
                                and item["type"] == "trace"
                                and item["trace"]["kind"] == "model"
                                and item["trace"]["phase"] == "start"]
                assert model_starts and "4 messages, 1 tools" in model_starts[0]["input"], model_starts
                print("PASS: current tool used after failure in the same server session", flush=True)
                server.mode = "interrupt"
                with server.call_lock:
                    before = server.calls
                live_voice_interrupt(device_id, Path(directory))
                with server.call_lock:
                    assert server.calls - before == 1, server.calls - before
        finally:
            server.shutdown()
            thread.join(timeout=5)


def memory_saved(character_id, session_id):
    # Only query the disposable database. Never expose a memory-management API
    # merely to inspect a test.
    query = (
        "SELECT IF((SELECT COUNT(*) FROM conversation_messages "
        f"WHERE character_id={int(character_id)} AND session_id='{uuid.UUID(session_id)}')=2 "
        "AND EXISTS(SELECT 1 FROM memory_core_states "
        f"WHERE character_id={int(character_id)} AND CONCAT(stable, dynamic) LIKE '%紫色%'), 1, 0)"
    )
    wait_for_mysql(query, "conversation or consolidated color preference was not persisted")


def wait_for_mysql(query, failure):
    container = os.environ["PERSONAOS_CI_MYSQL_CONTAINER"]
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        result = subprocess.check_output([
            "docker", "exec", "-e", "MYSQL_PWD=ci-test-only", container,
            "mysql", "-u", "ci_user", "-D", "personaos_ci",
            "--default-character-set=utf8mb4", "-N", "-B", "-e", query,
        ], timeout=5)
        if result.strip() == b"1":
            return
        time.sleep(0.5)
    raise AssertionError(failure)


def live_configured_tool_feedback(device_id, voice_id):
    configured_tool, _ = api("POST", "/api/capability-resources", {
        "kind": "tool", "code": "query_device_badge", "name": "徽章编号查询",
        "description": "查询设备专属徽章的真实编号，用户询问时必须调用。",
        "reference": "ci_badge", "provider": "http", "enabled": True,
        "tool_config": json.dumps({"method": "GET", "input_schema": {"type": "object", "properties": {}}}),
    }, expected=201)
    api("PUT", f"/api/device-types/{device_id}/capability-draft", {
        "voice_id": voice_id, "tool_ids": [configured_tool["id"]],
        "skill_ids": [], "knowledge_base_ids": [],
    })
    published, _ = api("PUT", f"/api/device-types/{device_id}/active-config", {})
    assert published["tools"][0]["tool_config"] == configured_tool["tool_config"]
    live_tool_feedback(device_id)

    # Restore the voice-only snapshot before memory and knowledge acceptance.
    api("PUT", f"/api/device-types/{device_id}/capability-draft", {
        "voice_id": voice_id, "tool_ids": [], "skill_ids": [], "knowledge_base_ids": [],
    })
    published, _ = api("PUT", f"/api/device-types/{device_id}/active-config", {})
    assert not published.get("tools"), published.get("tools")



def configure_paid_providers(character_only=False):
    configs_path = "/api/system/provider-configs"
    statuses, _ = api("GET", "/api/demo/status")
    assert not statuses["llm"] and not statuses["knowledge"], statuses
    assert not statuses["tts"]["aliyun"], statuses
    secrets = []

    def configure(service, changes, secret_fields=()):
        path = f"{configs_path}/{service}"
        view, _ = api("PATCH", path, changes)
        assert view["source"] == "database", service
        for field in secret_fields:
            assert field not in view["values"] and view["secrets"][field] is bool(changes[field]), (service, field)
            if changes[field]:
                secrets.append(changes[field])

    configure("llm", {
        "api_key": os.environ["PERSONAOS_LLM_API_KEY"],
        "model": os.environ["PERSONAOS_LLM_MODEL"],
        "base_url": os.environ.get("PERSONAOS_LLM_BASE_URL", ""),
        "extra_fields": os.environ.get("PERSONAOS_LLM_EXTRA_FIELDS", ""),
    }, ("api_key",))
    ark = {"ark_api_key": os.environ["PERSONAOS_EMBEDDING_API_KEY"]}
    if character_only:
        configure("volcengine", ark, ("ark_api_key",))
    else:
        configure("asr", {"provider": "aliyun"})
        configure("aliyun", {"api_key": os.environ["DASHSCOPE_API_KEY"]}, ("api_key",))
        configure("volcengine", {
            **ark, "speech_api_key": os.environ.get("VOLCENGINE_API_KEY", ""),
        }, ("ark_api_key", "speech_api_key"))
        configure("deepseek", {"api_key": os.environ.get("DEEPSEEK_API_KEY", "")}, ("api_key",))
        request("PATCH", f"{configs_path}/asr", {"provider": "invalid"}, expected=400)
    views, _ = api("GET", configs_path)
    operation_logs, _, _ = request("GET", "/api/logs/operations")
    assert b"provider_config" in operation_logs, "No provider config audit entry"
    system_configs, _, _ = request("GET", "/api/system/configs")
    for record in (json.dumps(views).encode(), operation_logs, system_configs):
        assert all(secret.encode() not in record for secret in secrets), "Management response exposed a credential"
    statuses, _ = api("GET", "/api/demo/status")
    assert statuses["llm"] and statuses["knowledge"], statuses
    if character_only:
        print("PASS: admin-managed LLM and embedding credentials are redacted and hot-applied", flush=True)
    else:
        asr = next(view for view in views if view["id"] == "asr")
        assert asr["source"] == "database" and asr["values"]["provider"] == "aliyun", asr
        assert statuses["asr"] and statuses["tts"]["aliyun"], statuses
        print("PASS: admin-managed paid credentials are redacted and hot-applied; invalid update was rejected", flush=True)


def live_admin_volcengine(device_id, original_voice, directory):
    voice_id = os.environ.get("VOLCENGINE_TTS_VOICE")
    if not os.environ.get("VOLCENGINE_API_KEY") or not voice_id:
        print("Volcengine admin ASR/TTS NOT VALIDATED: missing key or official voice.", flush=True)
        return
    voice, _ = api("POST", "/api/capability-resources", {
        "kind": "voice", "code": "live_seed_voice", "name": "CI Seed voice",
        "provider": "volcengine", "reference": voice_id, "enabled": True,
    }, expected=201)

    def apply_voice(voice_id):
        api("PUT", f"/api/device-types/{device_id}/capability-draft", {
            "voice_id": voice_id, "tool_ids": [], "skill_ids": [], "knowledge_base_ids": [],
        })
        api("PUT", f"/api/device-types/{device_id}/active-config", {})

    apply_voice(voice["id"])
    api("PATCH", "/api/system/provider-configs/asr", {"provider": "volcengine"})
    try:
        audio, _ = synthesize(device_id, SAMPLE, directory / "db-seed.ogg")
        data, _, _ = request("POST", "/api/demo/asr", audio, media_type="audio/ogg;codecs=opus")
        text = json.loads(data)["data"]["text"]
        assert "紫色" in text, f"Volcengine ASR did not recognize test phrase: {text!r}"
        print("PASS: database-managed Seed-TTS and Volcengine ASR after live provider switch", flush=True)
    finally:
        api("PATCH", "/api/system/provider-configs/asr", {"provider": "aliyun"})
        apply_voice(original_voice)
    print("Trained clone status and synthesis NOT VALIDATED in this lane: requires an authorized existing clone.",
          flush=True)


def live_admin_search(device_id, voice_id, directory):
    if not os.environ.get("DEEPSEEK_API_KEY"):
        print("DeepSeek Search NOT VALIDATED: missing key.", flush=True)
        return
    tool, _ = api("POST", "/api/capability-resources", {
        "kind": "tool", "code": "live_db_search", "name": "CI live search",
        "provider": "builtin", "reference": "web_search", "enabled": True,
    }, expected=201)
    api("PUT", f"/api/device-types/{device_id}/capability-draft", {
        "voice_id": voice_id, "tool_ids": [tool["id"]], "skill_ids": [], "knowledge_base_ids": [],
    })
    api("PUT", f"/api/device-types/{device_id}/active-config", {})
    session = str(uuid.uuid4())
    stream_reply({
        "device_type_id": device_id, "message": "请先调用 web_search 搜索 Go 官方网站的 Go 1.26 发布说明，再给我一句摘要。",
        "history": [], "session_id": session,
    }, directory / "db-search.ogg")
    batch, _ = api("GET", f"/api/demo/sessions/{session}/events?after=0")
    results = [event["trace"] for event in batch["events"] if event.get("trace", {}).get("kind") == "tool"
               and event["trace"]["name"] == "web_search" and event["trace"]["phase"] == "end"]
    assert results, "LLM did not invoke web_search in the explicit search fixture"
    assert any(not result.get("error") and result.get("output", "").startswith("[")
               and '"url":' in result["output"] for result in results), results
    print("PASS: database-managed DeepSeek Search returned source links to the Agent", flush=True)


def main():
    api("POST", "/api/auth/login", {
        "username": "ciadmin", "password": "ci-administrator-only",
    })
    character, _ = api("POST", "/api/characters", {
        "code": "live_voice_character", "name": "语音测试角色",
        "persona": "用中文友好自然地回答，每次只说一到两句简短的话。",
    }, expected=201)
    device, _ = api("POST", "/api/device-types", {
        "code": "live_voice_device", "name": "语音测试设备",
        "character_id": character["id"], "has_camera": False,
        "has_microphone": True, "has_speaker": True,
    }, expected=201)
    voice, _ = api("POST", "/api/capability-resources", {
        "kind": "voice", "code": "live_voice_resource", "name": "真实云端音色",
        "reference": os.environ["DASHSCOPE_TTS_VOICE"],
        "provider": "aliyun", "enabled": True,
    }, expected=201)
    device_id = device["id"]
    api("PUT", f"/api/device-types/{device_id}/capability-draft", {
        "voice_id": voice["id"], "tool_ids": [], "skill_ids": [], "knowledge_base_ids": [],
    })
    active, _ = api("PUT", f"/api/device-types/{device_id}/active-config", {})
    assert active["voice"]["id"] == voice["id"]

    with tempfile.TemporaryDirectory(prefix="personaos-voice-") as directory:
        # The test sentence is synthetic and contains no real personal data.
        # Generate an actual spoken fixture with the configured cloud TTS.
        fixture, fixture_ms = synthesize(device_id, SAMPLE, Path(directory) / "input.ogg")
        print(f"Fixture TTS: {fixture_ms} ms", flush=True)
        start = time.monotonic()
        transcript, asr_ms, tail_ms = live_asr(fixture)
        assert "紫色" in transcript, f"ASR did not recognize test phrase: {transcript!r}"
        session = str(uuid.uuid4())
        reply, first_ms, stream_ms = stream_reply({
            "device_type_id": device_id, "message": transcript, "history": [],
            "remember": True, "session_id": session,
        }, Path(directory) / "reply.ogg")
        assert reply["character_name"] == character["name"]
        assert reply["memory_queued"]
        total_ms = round((time.monotonic() - start) * 1000)
        print(f"Live ASR: {asr_ms} ms (including capture); ASR tail: {tail_ms} ms; "
              f"reply first playable page: {first_ms} ms; "
              f"stream complete: {stream_ms} ms; end of audio upload + first playable reply page: {tail_ms + first_ms} ms; "
              f"API chain with audio verification: {total_ms} ms", flush=True)

        # Validate tool selection before unrelated memory consolidation can fail.
        live_configured_tool_feedback(device_id, voice["id"])

        # Accumulate new user content through the real Agent API rather than
        # bypassing the production threshold or forcing an extra memory call.
        for _ in range(2):
            extra, _ = api("POST", "/api/demo/chat", {
                "device_type_id": device_id,
                "message": "以下是无意义的测试填充，请只回答收到。" + (" test conversation filler." * 65),
                "history": [], "remember": True, "session_id": str(uuid.uuid4()),
            })
            assert extra["memory_queued"]
        memory_saved(character["id"], session)
        recalled, recall_ms = api("POST", "/api/demo/chat", {
            "device_type_id": device_id, "message": "我最喜欢什么颜色？",
            "history": [], "remember": True, "session_id": str(uuid.uuid4()),
        })
        assert "紫色" in recalled["reply"], f"new session did not recall the preference: {recalled['reply']!r}"
        print(f"Memory recall in new session without history: {recall_ms} ms", flush=True)

    knowledge, _ = api("POST", "/api/capability-resources", {
        "kind": "knowledge_base", "code": "live_voice_lore", "name": "角色专属知识",
        "provider": "redis", "enabled": True,
        "knowledge_filename": "lore.md", "knowledge_text": "月光徽章的编号是 LX-7429。",
    }, expected=201)
    assert knowledge["reference"].startswith("kb-")
    status, _ = api("GET", f"/api/capability-resources/{knowledge['id']}/knowledge-status")
    assert status["state"] == "indexed" and status["chunks"] > 0, status
    preview, _ = api("POST", f"/api/capability-resources/{knowledge['id']}/knowledge-search", {"query": "月光徽章的编号"})
    assert preview["version"] == knowledge["reference"]
    assert any("LX-7429" in item["content"] for item in preview["hits"]), preview
    print("PASS: real index inspection and direct knowledge retrieval", flush=True)
    api("PUT", f"/api/device-types/{device_id}/capability-draft", {
        "voice_id": voice["id"], "tool_ids": [], "skill_ids": [],
        "knowledge_base_ids": [knowledge["id"]],
    })
    api("PUT", f"/api/device-types/{device_id}/active-config", {})
    grounded, _ = api("POST", "/api/demo/chat", {
        "device_type_id": device_id, "message": "请检索专属知识库，月光徽章的编号是什么？",
        "history": [],
    })
    assert "LX-7429" in grounded["reply"], "knowledge retrieval did not ground the answer"
    print("PASS: uploaded Redis knowledge retrieved by real Eino Agent", flush=True)
    updated, _ = api("PATCH", f"/api/capability-resources/{knowledge['id']}", {
        "name": knowledge["name"], "provider": "redis", "enabled": True,
        "knowledge_filename": "lore-v2.md", "knowledge_text": "月光徽章的新编号是 LX-8530。",
    })
    assert updated["reference"] != knowledge["reference"]
    snapshot, _ = api("GET", f"/api/device-types/{device_id}/active-config")
    assert snapshot["knowledge_bases"][0]["reference"] == knowledge["reference"]
    published, _ = api("PUT", f"/api/device-types/{device_id}/active-config", {})
    assert published["knowledge_bases"][0]["reference"] == updated["reference"]
    print("PASS: document upload creates new immutable version; active snapshot changes only on apply", flush=True)


    with tempfile.TemporaryDirectory(prefix="personaos-provider-smoke-") as directory:
        live_admin_volcengine(device_id, voice["id"], Path(directory))
        live_admin_search(device_id, voice["id"], Path(directory))

    if json.loads(os.environ.get("PERSONAOS_LLM_EXTRA_FIELDS") or "{}").get("reasoning", {}).get("effort") != "none":
        print("Non-thinking mode NOT VALIDATED: configure reasoning.effort=none for a supported model.", flush=True)

    print("PASS: authenticated Opus ASR → streaming Eino → duplex Opus TTS; "
          "decoded audio and MySQL memory recall verified.", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--configure", action="store_true", help="configure the disposable API before acceptance")
    parser.add_argument("--character-only", action="store_true", help="configure only LLM and embedding; requires --configure")
    args = parser.parse_args()
    if args.character_only and not args.configure:
        parser.error("--character-only requires --configure")
    if args.configure:
        api("POST", "/api/auth/login", {"username": "ciadmin", "password": "ci-administrator-only"})
        configure_paid_providers(character_only=args.character_only)
    else:
        main()
