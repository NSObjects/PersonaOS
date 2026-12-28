"""Exercise the TTS startup receive/main-task interleaving on the real callbacks."""

import os
import shlex
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

from test_startup_wake_word_hint import definition


ROOT = Path(__file__).resolve().parents[2]


class TtsStartupTest(unittest.TestCase):
    def test_audio_arriving_before_speaking_state_is_preserved(self):
        application = (ROOT / "main/application.cc").read_text(encoding="utf-8")
        incoming = definition(application, "protocol_->OnIncomingAudio(") + ");"
        tts_region = application[application.index('if (strcmp(state->valuestring, "start")'):]
        start = definition(tts_region, "ScheduleVoice([this, epoch]()") + ");"
        begin = definition(application, "uint32_t Application::BeginTts()")
        clear = definition(application, "void Application::ClearTtsBufferLocked()")
        cancel = definition(application, "void Application::CancelTts()")
        speaking_state = definition(application, "void Application::HandleStateChangedEvent()")
        speaking = speaking_state.split("case kDeviceStateSpeaking:", 1)[1].split(
            "case kDeviceStateNotifying:", 1
        )[0]

        source = r'''
#include <cassert>
#include <cstdint>
#include <deque>
#include <functional>
#include <memory>
#include <mutex>
#include <utility>
#include <vector>

#define TAG "TtsStartupTest"
#define ESP_LOGW(...) (++warning_count)

int warning_count = 0;

struct AudioStreamPacket {
    int id;
};
using Packet = std::unique_ptr<AudioStreamPacket>;

struct Protocol {
    std::function<void(Packet)> receive;
    void OnIncomingAudio(std::function<void(Packet)> callback) {
        receive = std::move(callback);
    }
    void Send(int id) {
        receive(std::make_unique<AudioStreamPacket>(AudioStreamPacket{id}));
    }
};

Protocol protocol;

enum DeviceState {
    kDeviceStateIdle,
    kDeviceStateListening,
    kDeviceStateSpeaking,
    kDeviceStateNotifying,
};
enum ListeningMode {
    kListeningModeAutoStop,
    kListeningModeManualStop,
    kListeningModeRealtime,
};

namespace Lang::Strings { constexpr const char* SPEAKING = "speaking"; }

struct Display {
    void SetStatus(const char*) {}
};

struct AudioService {
    std::vector<int> decoded;
    int reset_count = 0;
    bool mic = true;
    bool wake = false;

    bool PushPacketToDecodeQueue(Packet packet) {
        decoded.push_back(packet->id);
        return true;
    }
    void ResetDecoder() {
        ++reset_count;
        decoded.clear();
    }
    void EnableVoiceProcessing(bool enabled) { mic = enabled; }
    void EnableWakeWordDetection(bool enabled) { wake = enabled; }
    bool IsAfeWakeWord() const { return false; }
};

struct Application {
    Protocol* protocol_ = &protocol;
    AudioService audio_service_;
    Display display_;
    std::deque<std::function<void()>> tasks;
    DeviceState state = kDeviceStateListening;
    ListeningMode listening_mode_ = kListeningModeAutoStop;
    bool auto_reply_pending_ = false;
    bool aborted_ = true;
    std::mutex tts_buffer_mutex_;
    static constexpr size_t kTtsStartupFrames = 8;
    std::vector<Packet> pending_tts_packets_;
    uint32_t tts_epoch_ = 0;
    bool tts_start_pending_ = false;
    bool tts_overflow_logged_ = false;
    bool tts_accepting_ = false;

    void ScheduleVoice(std::function<void()>&& callback) {
        tasks.push_back(std::move(callback));
    }
    void Flush() {
        while (!tasks.empty()) {
            auto callback = std::move(tasks.front());
            tasks.pop_front();
            callback();
        }
    }
    DeviceState GetDeviceState() const { return state; }
    bool SetDeviceState(DeviceState next) { state = next; return true; }

    uint32_t BeginTts();
    void ClearTtsBufferLocked();
    void CancelTts();

    void RegisterCallbacks() {
        @incoming
    }
    void StartTts() {
        const auto epoch = BeginTts();
        @start
    }
    void HandleSpeakingStateChanged() {
        auto display = &display_;
        switch (state) {
            case kDeviceStateSpeaking:
                @speaking
                break;
            default:
                break;
        }
    }
};

PLACEHOLDER
int main() {
    Application app;
    app.RegisterCallbacks();

    // The server can send the first Opus frames before the scheduled tts/start
    // callback runs on the main task. Keep a bounded startup burst and warn once.
    app.StartTts();
    for (int id = 0; id < 10; ++id) {
        protocol.Send(id);
    }
    assert(app.pending_tts_packets_.size() == app.kTtsStartupFrames);
    assert(app.tts_overflow_logged_ && warning_count == 1);
    app.Flush();

    assert(app.state == kDeviceStateSpeaking);
    assert(app.audio_service_.decoded == std::vector<int>({0, 1, 2, 3, 4, 5, 6, 7}));
    assert(app.pending_tts_packets_.empty());
    assert(app.pending_tts_packets_.capacity() == 0);
    assert(!app.tts_overflow_logged_ && app.audio_service_.reset_count == 1);
    assert(!app.audio_service_.mic);

    // The state event is delivered after SetDeviceState(). It must not erase
    // the frames that were released after the decoder reset.
    app.HandleSpeakingStateChanged();
    protocol.Send(10);
    assert(app.audio_service_.decoded == std::vector<int>({0, 1, 2, 3, 4, 5, 6, 7, 10}));

    // Cancellation fences a queued startup callback and drops its packets.
    app.state = kDeviceStateListening;
    app.StartTts();
    protocol.Send(11);
    app.CancelTts();
    app.Flush();
    assert(app.state == kDeviceStateListening);
    assert(app.audio_service_.decoded.back() == 10);
    assert(!app.tts_start_pending_ && !app.tts_accepting_);
    assert(app.pending_tts_packets_.empty() && app.pending_tts_packets_.capacity() == 0);

    // A newer start supersedes an older queued start and retains only its burst.
    app.StartTts();
    protocol.Send(12);
    app.StartTts();
    protocol.Send(13);
    app.Flush();
    assert(app.state == kDeviceStateSpeaking);
    assert(app.audio_service_.decoded == std::vector<int>({13}));
    protocol.Send(14);
    assert(app.audio_service_.decoded == std::vector<int>({13, 14}));

    // Once canceled, late packets are no longer accepted even if the state is Speaking.
    app.CancelTts();
    protocol.Send(15);
    assert(app.audio_service_.decoded == std::vector<int>({13, 14}));
}
'''
        source = source.replace("@incoming", incoming)
        source = source.replace("@start", start)
        source = source.replace("@speaking", speaking)
        source = source.replace("PLACEHOLDER", begin + "\n" + clear + "\n" + cancel)
        compiler = shlex.split(os.environ.get("CXX", "c++"))
        if not compiler or shutil.which(compiler[0]) is None:
            self.skipTest("requires a host C++ compiler")
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            input_file = path / "tts_startup.cc"
            executable = path / "tts_startup"
            input_file.write_text(source, encoding="utf-8")
            compiled = subprocess.run(
                compiler + ["-std=c++17", str(input_file), "-o", str(executable)],
                capture_output=True,
                text=True,
            )
            self.assertEqual(compiled.returncode, 0, compiled.stdout + compiled.stderr)
            result = subprocess.run([str(executable)], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)


if __name__ == "__main__":
    unittest.main()
