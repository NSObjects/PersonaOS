"""Focused paid WebSocket acceptance; no browser, Redis, or OTA dependency."""

import ctypes as C
import ctypes.util
import json
import os
import time
import uuid

import websocket

from voice_live import api, request

SAMPLE = "你好，我最喜欢的颜色是紫色。"
RATE = 16000
FRAME = 960


def ogg_packets(data):
    """Extract input fixture packets, including packets spanning Ogg pages."""
    pending = bytearray()
    pos = 0
    while pos < len(data):
        assert data[pos:pos + 4] == b"OggS" and pos + 27 <= len(data)
        n = data[pos + 26]
        table = data[pos + 27:pos + 27 + n]
        assert len(table) == n
        body = pos + 27 + n
        for size in table:
            assert body + size <= len(data)
            pending.extend(data[body:body + size])
            body += size
            if size < 255:
                packet = bytes(pending)
                pending.clear()
                if not packet.startswith((b"OpusHead", b"OpusTags")):
                    yield packet
        pos = body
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
                if rate == 24000:
                    assert n == 480, f"unexpected device downlink samples {n}"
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


def open_device(device):
    ws = websocket.create_connection(
        "ws://127.0.0.1:9322/api/device/ws", timeout=60, suppress_origin=True,
        header={"Authorization": "Bearer " + device["token"], "Device-Id": device["device"]["mac"],
                "Client-Id": str(uuid.uuid4()), "Protocol-Version": "1"},
    )
    ws.send(json.dumps({"type": "hello", "version": 1, "transport": "websocket",
                       "audio_params": {"format": "opus", "sample_rate": RATE, "channels": 1, "frame_duration": 60}}))
    hello = json.loads(ws.recv())
    assert hello["type"] == "hello" and hello["session_id"]
    assert hello["audio_params"] == {"format": "opus", "sample_rate": 24000, "channels": 1, "frame_duration": 20}
    return ws, hello["session_id"]


def turn(ws, sid, codec, samples, mode, abort=False):
    control(ws, sid, "listen", state="start", mode=mode)
    start = time.monotonic()
    for index, packet in enumerate(codec.capture(samples)):
        time.sleep(max(0, start + index * .06 - time.monotonic()))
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
        pcm = codec.decode(packets, 24000)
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


def main():
    device, fixture = provision()
    codec = Opus()
    samples = codec.decode(ogg_packets(fixture), RATE)
    assert len(samples) > RATE // 4
    ws, sid = open_device(device)
    try:
        turn(ws, sid, codec, samples, "manual")
        await_trace(device["device"]["id"], sid, 1, False)
        turn(ws, sid, codec, samples, "auto", abort=True)
        await_trace(device["device"]["id"], sid, 2, True)
        api("DELETE", f"/api/device-instances/{device['device']['id']}")
        # Revocation closes the active socket, not just subsequent handshakes.
        ws.settimeout(3)
        try:
            assert ws.recv() == ""
        except websocket.WebSocketConnectionClosedException:
            pass
    finally:
        ws.close()
    print("PASS: real device ASR → Eino → Seed-TTS, native Opus decode, auto endpoint, abort, revocation, traces", flush=True)


if __name__ == "__main__":
    main()
