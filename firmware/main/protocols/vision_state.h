#pragma once

#include <algorithm>
#include <cctype>
#include <cstdint>
#include <string>
#include "device_session_wire.h"

namespace vision {
constexpr char kFeature[] = "vision_jpeg";

// Only an exact same-origin sibling of the provisioned WS endpoint may
// receive a bearer token. Plain HTTP uploads are restricted to literal private
// or loopback IPv4 addresses. Never accept a redirect or a server-selected host.
inline bool IsLocalIPv4Authority(std::string_view authority) {
    const auto port_separator = authority.find(':');
    const auto host = authority.substr(0, port_separator);
    if (host.empty() || host.find(':') != std::string_view::npos)
        return false;
    if (port_separator != std::string_view::npos) {
        const auto port = authority.substr(port_separator + 1);
        if (port.empty() || port.size() > 5)
            return false;
        unsigned value = 0;
        for (char digit : port) {
            if (!std::isdigit(static_cast<unsigned char>(digit)))
                return false;
            value = value * 10 + static_cast<unsigned>(digit - '0');
            if (value > 65535)
                return false;
        }
        if (value == 0)
            return false;
    }
    unsigned octets[4] = {};
    size_t start = 0;
    for (size_t index = 0; index < 4; ++index) {
        const auto end = host.find('.', start);
        const auto part =
            host.substr(start, end == std::string_view::npos ? host.size() - start : end - start);
        if (part.empty() || part.size() > 3)
            return false;
        unsigned value = 0;
        for (char digit : part) {
            if (!std::isdigit(static_cast<unsigned char>(digit)))
                return false;
            value = value * 10 + static_cast<unsigned>(digit - '0');
            if (value > 255)
                return false;
        }
        octets[index] = value;
        if (index < 3) {
            if (end == std::string_view::npos)
                return false;
            start = end + 1;
        } else if (end != std::string_view::npos) {
            return false;
        }
    }
    return octets[0] == 10 || octets[0] == 127 || (octets[0] == 192 && octets[1] == 168) ||
           (octets[0] == 172 && octets[1] >= 16 && octets[1] <= 31);
}

inline std::string UploadURL(std::string_view socket) {
    constexpr std::string_view suffix = "/device/ws";
    std::string_view socket_scheme;
    std::string_view upload_scheme;
    size_t scheme_size = 0;
    const bool plain = socket.substr(0, 5) == "ws://";
    if (plain) {
        socket_scheme = "ws://";
        upload_scheme = "http://";
        scheme_size = socket_scheme.size();
    } else if (socket.substr(0, 6) == "wss://") {
        socket_scheme = "wss://";
        upload_scheme = "https://";
        scheme_size = socket_scheme.size();
    } else {
        return {};
    }
    const auto path_start = socket.find('/', scheme_size);
    if (socket.size() > 512 || socket.find_first_of("@?#%\\\r\n\t ") != std::string_view::npos ||
        socket.find("/../") != std::string_view::npos || path_start <= scheme_size ||
        socket.size() < scheme_size + suffix.size() ||
        socket.substr(socket.size() - suffix.size()) != suffix ||
        (plain && !IsLocalIPv4Authority(socket.substr(scheme_size, path_start - scheme_size)))) {
        return {};
    }
    return std::string(upload_scheme) +
           std::string(socket.substr(scheme_size, socket.size() - scheme_size - suffix.size())) +
           "/device/vision/frame";
}

struct Config {
    uint64_t revision = 0;
    int interval_ms = 0;
    bool enabled = false;
};

inline bool ParseConfig(const cJSON* root, const std::string& session, const std::string& url,
                        Config& out) {
    using namespace device_session;
    if (!ValidID(session) || url.empty() ||
        !ExactFields(root, {"type", "state", "session_id", "revision", "enabled", "interval_ms",
                            "upload_url"}) ||
        StringField(root, "type") != "vision" || StringField(root, "state") != "config" ||
        StringField(root, "session_id") != session || StringField(root, "upload_url") != url) {
        return false;
    }
    auto rev = cJSON_GetObjectItemCaseSensitive(root, "revision");
    auto interval = cJSON_GetObjectItemCaseSensitive(root, "interval_ms");
    auto enabled = cJSON_GetObjectItemCaseSensitive(root, "enabled");
    if (!cJSON_IsBool(enabled) || !cJSON_IsNumber(rev) || !std::isfinite(rev->valuedouble) ||
        rev->valuedouble < 1 || rev->valuedouble > static_cast<double>(kMaxExactJSONInteger) ||
        std::floor(rev->valuedouble) != rev->valuedouble || !cJSON_IsNumber(interval) ||
        interval->valueint < 500 || interval->valueint > 5000 ||
        interval->valuedouble != interval->valueint) {
        return false;
    }
    out = {static_cast<uint64_t>(rev->valuedouble), interval->valueint, cJSON_IsTrue(enabled) != 0};
    return true;
}

enum class Status { Stopped, Starting, Running, Error };

// Synchronized externally by VisionService. A ticket identifies an authorization,
// not a frame: an obsolete upload must not change the new session's status.
class State {
public:
    void Reset() {
        ++ticket_;
        config_ = {};
        sequence_ = 0;
        backoff_ = 0;
        status_ = Status::Stopped;
        pending_ = false;
    }
    bool Apply(Config next) {
        if (next.revision == 0 || next.revision < config_.revision)
            return false;
        if (next.revision == config_.revision) {
            if (next.enabled != config_.enabled || next.interval_ms != config_.interval_ms)
                return false;
            pending_ = status_ != Status::Starting;
            return true;
        }
        ++ticket_;
        config_ = next;
        backoff_ = 0;
        status_ = next.enabled ? Status::Starting : Status::Stopped;
        pending_ = !next.enabled;
        return true;
    }
    uint64_t Ticket() const { return ticket_; }
    bool Active(uint64_t ticket) const {
        return ticket == ticket_ && (status_ == Status::Starting || status_ == Status::Running);
    }
    uint64_t NextFrame(uint64_t ticket) {
        if (!Active(ticket) || sequence_ == UINT64_MAX)
            return 0;
        return ++sequence_;
    }
    uint64_t Revision() const { return config_.revision; }
    bool Started(uint64_t ticket) {
        if (!Active(ticket))
            return false;
        if (status_ == Status::Starting) {
            status_ = Status::Running;
            pending_ = true;
        }
        return true;
    }
    // Return the delay until the next NEW capture. Never retry an old JPEG.
    int Complete(uint64_t ticket, int code) {
        if (!Active(ticket))
            return 0;
        if (code == 401 || code == 403 || code == 409 || code == 0) {
            status_ = Status::Error;
            pending_ = true;
            return 0;
        }
        if (code == 204) {
            backoff_ = 0;
            return config_.interval_ms;
        }
        backoff_ = std::min(30000, 2 * std::max(config_.interval_ms, backoff_));
        return backoff_;
    }
    std::string TakeAck(const std::string& session) {
        if (!pending_ || !device_session::ValidID(session))
            return {};
        pending_ = false;
        auto status = status_ == Status::Stopped   ? "stopped"
                      : status_ == Status::Running ? "running"
                                                   : "error";
        return "{\"type\":\"vision\",\"state\":\"ack\",\"session_id\":\"" + session +
               "\",\"revision\":" + std::to_string(config_.revision) + ",\"status\":\"" + status +
               "\"}";
    }

private:
    Config config_;
    uint64_t ticket_ = 0, sequence_ = 0;
    int backoff_ = 0;
    Status status_ = Status::Stopped;
    bool pending_ = false;
};

// Apply the interval between starts. A slow success has already consumed
// its interval. Never queue missed frames or shorten a retry backoff.
inline int NextWaitMs(int code, int delay, int64_t elapsed) {
    if (code != 204 || delay <= 0)
        return delay;
    return elapsed >= delay ? 1 : delay - static_cast<int>(elapsed);
}

template <class Write, class Live>
bool WriteAll(const uint8_t* bytes, size_t size, Write write, Live live) {
    while (size > 0 && live()) {
        auto n = std::min<size_t>(size, 4096);
        int sent = write(reinterpret_cast<const char*>(bytes), n);
        if (sent <= 0 || static_cast<size_t>(sent) > n)
            return false;
        bytes += sent;
        size -= sent;
    }
    return size == 0 && live();
}
}  // namespace vision
