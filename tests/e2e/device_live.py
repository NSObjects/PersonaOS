"""Paid acceptance for the device and browser WebSocket endpoints."""

import base64
from contextlib import closing
import ctypes as C
import ctypes.util
import json
import os
import time
import uuid

import websocket

from voice_live import BASE, COOKIE_JAR, api, request

SAMPLE = "你好，我最喜欢的颜色是紫色。"
RATE = 16000
DOWNLINK_RATE = 24000
FRAME_MS = 60
FRAME = RATE * FRAME_MS // 1000
DOWNLINK_FRAME_SAMPLES = DOWNLINK_RATE * FRAME_MS // 1000


def ogg_pages(data):
    pos = 0
    while pos < len(data):
        assert data[pos:pos + 4] == b"OggS" and pos + 27 <= len(data)
        table_start = pos + 27
        body_start = table_start + data[pos + 26]
        assert body_start <= len(data)
        end = body_start + sum(data[table_start:body_start])
        assert end <= len(data)
        yield data[pos:end]
        pos = end


def ogg_packets(data):
    """Extract packets, including packets spanning Ogg pages."""
    pending = bytearray()
    for page in ogg_pages(data):
        body = 27 + page[26]
        for size in page[27:body]:
            pending.extend(page[body:body + size])
            body += size
            if size < 255:
                packet = bytes(pending)
                pending.clear()
                if not packet.startswith((b"OpusHead", b"OpusTags")):
                    yield packet
    assert not pending


class Opus:
    """Use the runner's native Opus library to emulate hardware codecs."""

    def __init__(self):
        path = ctypes.util.find_library("opus")
        assert path, "libopus unavailable"
        self.lib = C.CDLL(path)
        for name, restype, args in (
            ("opus_decoder_create", C.c_void_p, [C.c_int, C.c_int, C.POINTER(C.c_int)]),
            ("opus_decoder_destroy", None, [C.c_void_p]),
            ("opus_decode", C.c_int, [C.c_void_p, C.c_char_p, C.c_int, C.POINTER(C.c_int16), C.c_int, C.c_int]),
            ("opus_encoder_create", C.c_void_p, [C.c_int, C.c_int, C.c_int, C.POINTER(C.c_int)]),
            ("opus_encoder_destroy", None, [C.c_void_p]),
            ("opus_encode", C.c_int, [C.c_void_p, C.POINTER(C.c_int16), C.c_int, C.c_char_p, C.c_int]),
        ):
            fn = getattr(self.lib, name)
            fn.restype, fn.argtypes = restype, args

    def decode(self, packets, rate):
        err = C.c_int()
        decoder = self.lib.opus_decoder_create(rate, 1, C.byref(err))
        assert decoder and err.value == 0
        buf = (C.c_int16 * (rate * 120 // 1000))()
        samples = []
        try:
            for packet in packets:
                n = self.lib.opus_decode(decoder, packet, len(packet), buf, len(buf), 0)
                assert n > 0, f"Opus decoder error {n}"
                if rate == DOWNLINK_RATE:
                    assert n == DOWNLINK_FRAME_SAMPLES, (
                        f"unexpected device downlink samples {n}, expected {DOWNLINK_FRAME_SAMPLES}"
                    )
                samples.extend(buf[:n])
        finally:
            self.lib.opus_decoder_destroy(decoder)
        return samples

    def capture(self, samples):
        # Supply 1.2s actual encoded silence for the auto endpoint.
        samples = samples + [0] * (RATE * 12 // 10)
        samples.extend([0] * (-len(samples) % FRAME))
        err = C.c_int()
        encoder = self.lib.opus_encoder_create(RATE, 1, 2048, C.byref(err))
        assert encoder and err.value == 0
        output = C.create_string_buffer(4000)
        try:
            for i in range(0, len(samples), FRAME):
                pcm = (C.c_int16 * FRAME)(*samples[i:i + FRAME])
                size = self.lib.opus_encode(encoder, pcm, FRAME, output, len(output))
                assert size > 0
                yield output.raw[:size]
        finally:
            self.lib.opus_encoder_destroy(encoder)


def provision():
    api("POST", "/api/auth/login", {"username": "ciadmin", "password": "ci-administrator-only"})
    path = "/api/system/provider-configs"
    api("PATCH", path + "/llm", {
        "api_key": os.environ["PERSONAOS_LLM_API_KEY"],
        "model": "deepseek-flash", "base_url": "https://api.deepseek.com",
        "extra_fields": '{"reasoning":{"effort":"none"}}',
    })
    api("PATCH", path + "/volcengine", {"speech_api_key": os.environ["VOLCENGINE_API_KEY"]})
    api("PATCH", path + "/asr", {"provider": "volcengine"})
    character, _ = api("POST", "/api/characters", {
        "code": "device_live_character", "name": "设备验收角色",
        "persona": "用中文回复一句简短的话，明确回应用户刚才说的颜色。",
    }, expected=201)
    device_type, _ = api("POST", "/api/device-types", {
        "code": "device_live_type", "name": "设备验收型号", "character_id": character["id"],
        "has_camera": False, "has_microphone": True, "has_speaker": True,
    }, expected=201)
    voice, _ = api("POST", "/api/capability-resources", {
        "kind": "voice", "code": "device_live_seed", "name": "设备验收音色",
        "provider": "volcengine", "reference": os.environ["VOLCENGINE_TTS_VOICE"], "enabled": True,
    }, expected=201)
    tid = device_type["id"]
    api("PUT", f"/api/device-types/{tid}/capability-draft", {
        "voice_id": voice["id"], "tool_ids": [], "skill_ids": [], "knowledge_base_ids": [],
    })
    api("PUT", f"/api/device-types/{tid}/active-config", {})
    device, _ = api("POST", "/api/device-instances", {
        "device_type_id": tid, "mac": "02:00:00:00:00:42",
    }, expected=201)
    data, mime, _ = request("POST", "/api/demo/tts", {"device_type_id": tid, "text": SAMPLE}, accept="audio/ogg")
    assert mime == "audio/ogg"
    return device, data


def control(ws, sid, kind, **fields):
    ws.send(json.dumps({"session_id": sid, "type": kind, **fields}))


def open_device(device, *, mac=None):
    ws = websocket.create_connection(
        "ws://127.0.0.1:9322/api/device/ws", timeout=60, suppress_origin=True,
        header={"Authorization": "Bearer " + device["token"], "Device-Id": mac or device["device"]["mac"],
                "Client-Id": str(uuid.uuid4()), "Protocol-Version": "1"},
    )
    try:
        ws.send(json.dumps({"type": "hello", "version": 1, "transport": "websocket",
                           "audio_params": {"format": "opus", "sample_rate": RATE, "channels": 1,
                                            "frame_duration": FRAME_MS}}))
        hello = json.loads(ws.recv())
        assert hello["type"] == "hello" and hello["session_id"]
        expected = {"format": "opus", "sample_rate": DOWNLINK_RATE, "channels": 1,
                    "frame_duration": FRAME_MS}
        assert hello["audio_params"] == expected, (
            f"unexpected device audio parameters: {hello['audio_params']!r}, expected {expected!r}"
        )
        return ws, hello["session_id"]
    except Exception:
        ws.close()
        raise


def turn(ws, sid, codec, samples, mode, abort=False):
    control(ws, sid, "listen", state="start", mode=mode)
    start = time.monotonic()
    for index, packet in enumerate(codec.capture(samples)):
        time.sleep(max(0, start + index * FRAME_MS / 1000 - time.monotonic()))
        ws.send_binary(packet)
    if mode == "manual":
        control(ws, sid, "listen", state="stop")
    recognized = False
    speaking = False
    packets = []
    while True:
        message = ws.recv()
        if isinstance(message, bytes):
            assert recognized and speaking and message
            assert len(packets) < 3000
            packets.append(message)
            if abort and len(packets) == 1:
                control(ws, sid, "abort")
            continue
        event = json.loads(message)
        assert event["session_id"] == sid
        if event["type"] == "stt":
            assert not recognized and "紫色" in event["text"], event
            recognized = True
        elif event["type"] == "tts":
            if event["state"] == "start":
                assert recognized and not speaking
                speaking = True
            elif event["state"] == "stop":
                assert speaking and packets
                break
    assert recognized and speaking
    if not abort:
        pcm = codec.decode(packets, DOWNLINK_RATE)
        assert len(pcm) >= 2400 and max(map(abs, pcm)) > 100
    print(f"PASS device {mode}: downlink packets={len(packets)} abort={abort}", flush=True)


def await_trace(device_id, sid, number, canceled):
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        traces, _ = api("GET", f"/api/device-instances/{device_id}/traces")
        trace = next((item for item in traces if item["session_id"] == sid and item["turn"] == number), None)
        if trace:
            if canceled:
                assert trace.get("failure", {}).get("code") == "canceled", trace.get("failure")
            else:
                assert not trace.get("failure") and trace["downlink_packets"] > 0
                stages = {(item["kind"], item["phase"]) for item in trace["events"]}
                assert {("asr", "end"), ("model", "end"), ("audio", "end")} <= stages, stages
            print(f"TRACE turn={number} duration={trace['duration_ms']}ms "
                  f"first downlink={trace['first_downlink_ms']}ms", flush=True)
            return
        time.sleep(.2)
    raise AssertionError("completed device trace missing")


def expect_unauthorized(device, *, mac=None):
    try:
        ws, _ = open_device(device, mac=mac)
    except websocket.WebSocketBadStatusException as exc:
        assert exc.status_code == 401, exc.status_code
    else:
        ws.close()
        raise AssertionError("unexpected device WebSocket upgrade")


def reconnect(device):
    deadline = time.monotonic() + 5
    while True:
        try:
            return open_device(device)
        except websocket.WebSocketBadStatusException as exc:
            if exc.status_code != 409 or time.monotonic() >= deadline:
                raise
            time.sleep(.1)


def browser_voice(device_type_id, fixture, codec):
    cookie = "; ".join(f"{item.name}={item.value}" for item in COOKIE_JAR)
    assert cookie, "browser acceptance requires an authenticated session"
    base = BASE.replace("http://", "ws://", 1)
    url = f"{base}/api/demo/voice/live?format=ogg&device_type_id={device_type_id}&session_id={uuid.uuid4()}"
    ws = websocket.create_connection(url, timeout=60, origin=BASE, cookie=cookie)
    try:
        ready = json.loads(ws.recv())
        assert ready["type"] == "ready", ready
        start = time.monotonic()
        for page in ogg_pages(fixture):
            granule = int.from_bytes(page[6:14], "little")
            if granule != (1 << 64) - 1:
                time.sleep(max(0, start + granule / 48000 - time.monotonic()))
            ws.send_binary(page)
        ws.send("end")
        recognized = False
        audio = bytearray()
        while True:
            event = json.loads(ws.recv())
            kind = event["type"]
            if kind == "stt":
                assert not recognized and "紫色" in event["text"], event
                recognized = True
            elif kind == "audio":
                assert recognized and event["mime"].startswith("audio/ogg")
                audio.extend(base64.b64decode(event["audio"], validate=True))
                assert len(audio) <= 2 * 1024 * 1024
            elif kind == "done":
                assert event["reply"]["reply"].strip()
                break
            elif kind == "error":
                raise AssertionError(event["error"])
        pcm = codec.decode(ogg_packets(audio), RATE)
        assert len(pcm) >= RATE // 10 and max(map(abs, pcm)) > 100
    finally:
        ws.close()
    print("PASS browser WebSocket: real ASR → Eino → Seed-TTS and Opus decode", flush=True)


def main():
    device, fixture = provision()
    codec = Opus()
    samples = codec.decode(ogg_packets(fixture), RATE)
    assert len(samples) > RATE // 4
    instance = device["device"]
    second_mac = "02:00:00:00:00:43"
    second, _ = api("POST", "/api/device-instances", {
        "device_type_id": instance["device_type_id"], "mac": second_mac,
    }, expected=201)
    expect_unauthorized(device, mac=second_mac)
    ws, sid = open_device(device)
    try:
        turn(ws, sid, codec, samples, "manual")
        await_trace(instance["id"], sid, 1, False)
        # Firmware can send buffered wake audio before detect and auto start.
        with closing(codec.capture(samples)) as wake_audio:
            ws.send_binary(next(wake_audio))
        control(ws, sid, "listen", state="detect", text="你好小智")
        turn(ws, sid, codec, samples, "auto", abort=True)
        await_trace(instance["id"], sid, 2, True)
        other, other_sid = open_device(second)
        try:
            assert other_sid != sid
            traces, _ = api("GET", f"/api/device-instances/{second['device']['id']}/traces")
            assert traces == [], "another device inherited voice traces"
        finally:
            other.close()
    finally:
        ws.close()
    ws, new_sid = reconnect(device)
    try:
        assert new_sid != sid
        api("DELETE", f"/api/device-instances/{instance['id']}")
        # Revocation closes the active socket, not just subsequent handshakes.
        ws.settimeout(3)
        try:
            assert ws.recv() == ""
        except websocket.WebSocketConnectionClosedException:
            pass
    finally:
        ws.close()
    expect_unauthorized(device)
    print("PASS device: real ASR → Eino → Seed-TTS, Opus decode, auto endpoint, abort, "
          "reconnect, isolation, revocation and traces", flush=True)
    browser_voice(instance["device_type_id"], fixture, codec)


if __name__ == "__main__":
    main()
