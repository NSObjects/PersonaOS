package usecase

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/speech"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const deviceReplyRate = 24000

type deviceReplyProgressKey struct{}

// WithDeviceReplyProgress gives the device transport a callback for upstream progress.
// The callback can run from the model sender and TTS receiver concurrently.
func WithDeviceReplyProgress(ctx context.Context, progress func() error) context.Context {
	return context.WithValue(ctx, deviceReplyProgressKey{}, progress)
}

// IsDeviceReply reports whether the device transport owns the reply timeout.
func IsDeviceReply(ctx context.Context) bool {
	_, ok := ctx.Value(deviceReplyProgressKey{}).(func() error)
	return ok
}

func reportDeviceReplyProgress(ctx context.Context) error {
	if progress, ok := ctx.Value(deviceReplyProgressKey{}).(func() error); ok && progress != nil {
		return progress()
	}
	return nil
}

type speechReply struct {
	reply          string
	scope          memory.Scope
	err            error
	firstText      time.Duration
	input          speechInputTiming
	deviceControls int
}

// speechInputTiming is owned by the serialized text sender. It records only
// timing and counts, never additional copies of user or model text.
type speechInputTiming struct {
	firstSent         time.Duration
	firstPunctuation  time.Duration
	modelDone         time.Duration
	inputClosed       time.Duration
	firstRunes        int
	runes             int
	sends             int
	firstWasWaiting   bool
	observeSpokenText func(string)
}

func (t *speechInputTiming) recordSend(text string, at time.Duration, waiting bool) {
	runes := utf8.RuneCountInString(text)
	if t.sends == 0 {
		t.firstSent, t.firstRunes, t.firstWasWaiting = at, runes, waiting
	}
	t.runes += runes
	t.sends++
	if t.observeSpokenText != nil {
		t.observeSpokenText(text)
	}
	if t.firstPunctuation == 0 && strings.ContainsAny(text, "。！？.!?\n") {
		t.firstPunctuation = at
	}
}

// ReplyRuntime binds the common Agent dependency for a transport adapter.
func (u *VoiceUsecase) ReplyRuntime(chat *ChatUsecase) func(context.Context, ChatInput, func(audio.Chunk) error) (ChatOutput, error) {
	return func(ctx context.Context, in ChatInput, emit func(audio.Chunk) error) (ChatOutput, error) {
		return u.StreamReply(ctx, chat, in, emit)
	}
}

// DeviceReplyRuntime streams PCM under the device transport's idle timeout.
// The device transport owns the turn deadline through WithDeviceReplyProgress,
// so the reply has no fixed total duration or byte budget.
func (u *VoiceUsecase) DeviceReplyRuntime(chat *ChatUsecase) func(context.Context, ChatInput, func(audio.Chunk) error) (ChatOutput, error) {
	return func(ctx context.Context, in ChatInput, emit func(audio.Chunk) error) (ChatOutput, error) {
		if !IsDeviceReply(ctx) {
			ctx = WithDeviceReplyProgress(ctx, nil)
		}
		return u.streamReplyWithSnapshots(ctx, chat, in, emit)
	}
}

// StreamReply forwards Eino text increments to one duplex TTS session and
// emits its audio in order. Chat and synthesis share the applied snapshot.
func (u *VoiceUsecase) StreamReply(ctx context.Context, chat *ChatUsecase, in ChatInput, emit func(audio.Chunk) error) (ChatOutput, error) {
	return u.streamReplyWithSnapshots(ctx, chat, in, emit)
}

func (u *VoiceUsecase) streamReplyWithSnapshots(ctx context.Context, chat *ChatUsecase, in ChatInput, emit func(audio.Chunk) error) (ChatOutput, error) {
	if u == nil || chat == nil || emit == nil {
		return ChatOutput{}, apperr.New(apperr.ErrInternalServer, "demo voice stream is not configured")
	}
	pinnedChat, err := chat.Snapshot(ctx)
	if err != nil {
		return ChatOutput{}, err
	}
	return u.streamReply(ctx, pinnedChat, in, emit)
}

func (u *VoiceUsecase) streamReply(ctx context.Context, chat *ChatUsecase, in ChatInput, emit func(audio.Chunk) error) (ChatOutput, error) {
	in.spoken = true
	active, err := chat.activeConfig(ctx, in)
	if err != nil {
		return ChatOutput{}, err
	}
	var runCtx context.Context
	var cancel context.CancelFunc
	if IsDeviceReply(ctx) {
		runCtx, cancel = context.WithCancel(ctx)
	} else {
		runCtx, cancel = context.WithTimeout(ctx, voiceTimeout)
	}
	defer cancel()
	releaseMemory := chat.beginMemoryTurn(runCtx, &in, active.Character.ID)
	defer releaseMemory()
	in.deviceControls = newDeviceControlTurn(runCtx, active)
	result, err := u.runPreparedReply(runCtx, cancel, chat, in, active, emit)
	if err != nil {
		return ChatOutput{}, err
	}
	if err := runCtx.Err(); err != nil {
		return ChatOutput{}, err
	}
	out := chat.completeChat(in, active, result.scope, result.reply)
	out.DeviceControls = result.deviceControls
	return out, nil
}

// runPreparedReply keeps speech preparation separate from control selection.
// The pinned voice generation is held only when preparation succeeds.
func (u *VoiceUsecase) runPreparedReply(ctx context.Context, cancel context.CancelFunc, chat *ChatUsecase, in ChatInput, active domain.PublishedDeviceConfig, emit func(audio.Chunk) error) (speechReply, error) {
	duplex, release, err := u.prepareReplySpeech(ctx, active)
	if ctxErr := ctx.Err(); ctxErr != nil {
		release()
		return speechReply{}, ctxErr
	}
	if err != nil {
		if in.deviceControls == nil || errors.Is(err, context.Canceled) {
			return speechReply{}, err
		}
		return runControlOnlyReply(ctx, chat, in, active, err)
	}
	defer release()
	output := ttsOutputFormat(active.Voice.Provider, true)
	if IsDeviceReply(ctx) {
		output = audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: deviceReplyRate, Channels: 1}
	}
	return runDuplexReply(ctx, cancel, chat, in, active, duplex, output, emit)
}

// prepareReplySpeech acquires a generation and validates duplex capability.
// Every failure releases any acquired generation before returning.
func (u *VoiceUsecase) prepareReplySpeech(ctx context.Context, active domain.PublishedDeviceConfig) (tts.DuplexSynthesizer, func(), error) {
	noop := func() {}
	if active.Voice == nil || !active.Voice.Enabled {
		return nil, noop, apperr.NewBadRequest("apply a voice to this device type first")
	}
	voice, release, err := u.Snapshot(ctx)
	if err != nil {
		return nil, noop, err
	}
	if voice.newSynth == nil {
		release()
		return nil, noop, apperr.New(apperr.ErrInternalServer, "demo voice stream is not configured")
	}
	duplex, err := voice.replySynthesizer(active.Voice.Provider)
	if err != nil {
		release()
		return nil, noop, err
	}
	return duplex, release, nil
}

// runControlOnlyReply is the same Agent/Decoder pipeline, not a retry.
// Unavailable speech is tolerated only for an actually submitted silent
// control reply. Waiting phrases are optional and must not disable controls.
func runControlOnlyReply(ctx context.Context, chat *ChatUsecase, in ChatInput, active domain.PublishedDeviceConfig, speechErr error) (speechReply, error) {
	in.expressive = false
	stage := startExecutionStage(ctx, "audio", "Prepare TTS", "")
	stage.finish("", speechErr)
	result := runSpeechReply(ctx, chat, in, active, func(text string, waiting bool) error {
		if waiting || strings.TrimSpace(text) == "" {
			return nil
		}
		return speechErr
	}, time.Now())
	if result.err != nil {
		return result, result.err
	}
	if result.deviceControls == 0 || strings.TrimSpace(result.reply) != "" {
		return result, speechErr
	}
	return result, ctx.Err()
}

func (u *VoiceUsecase) replySynthesizer(provider string) (tts.DuplexSynthesizer, error) {
	client, err := u.newSynth(provider)
	if err != nil {
		return nil, err
	}
	duplex, ok := client.(tts.DuplexSynthesizer)
	if !ok {
		return nil, tts.ErrDuplexUnsupported
	}
	return duplex, nil
}

func runDuplexReply(ctx context.Context, cancel context.CancelFunc, chat *ChatUsecase, in ChatInput, active domain.PublishedDeviceConfig, duplex tts.DuplexSynthesizer, format audio.Format, emit func(audio.Chunk) error) (speechReply, error) {
	start := time.Now()
	in.expressive = expressiveVoiceEnabled(active.Voice.Provider, duplex)
	request := tts.DuplexRequest{Voice: active.Voice.Reference, Format: format}
	if in.expressive {
		request.TextFormat = tts.TextInlineTag
	}
	detail := speechRequestDetail(active.Voice.Provider, duplex, request, in.expressive)
	sender := startDuplexReplySender(ctx, cancel, chat, in, active, start, detail)
	// Preserve eager handshake for ordinary replies. A device with executable
	// controls may legitimately finish without opening a synthesis session.
	if in.deviceControls != nil {
		select {
		case result := <-sender.done:
			logDuplexReplyTiming(result, 0, 0, time.Since(start))
			return result, result.err
		case <-sender.needed:
		}
	}
	openStage := startExecutionStage(ctx, "audio", "Open TTS", detail)
	// Cancellation may win after the sender requests a stream, or while
	// the stage observer runs. Avoid invoking the provider when already
	// canceled, but still join the sender through the common error path.
	var opened tts.DuplexStream
	err := ctx.Err()
	if err == nil {
		opened, err = duplex.OpenDuplex(ctx, request)
	}
	openStage.finish("", err)
	if err != nil {
		cancel()
		result := <-sender.done
		if errors.Is(err, context.Canceled) && result.err != nil && !errors.Is(result.err, context.Canceled) {
			return speechReply{}, result.err
		}
		return speechReply{}, fmt.Errorf("open duplex TTS: %w", err)
	}
	return receiveDuplexReply(ctx, cancel, sender, opened, format, emit, start, detail)
}

type duplexReplySender struct {
	needed chan struct{}
	ready  chan struct{}
	done   chan speechReply
	stream tts.DuplexStream
}

func startDuplexReplySender(ctx context.Context, cancel context.CancelFunc, chat *ChatUsecase, in ChatInput, active domain.PublishedDeviceConfig, start time.Time, detail string) *duplexReplySender {
	sender := &duplexReplySender{needed: make(chan struct{}, 1), ready: make(chan struct{}), done: make(chan speechReply, 1)}
	go func() {
		result := sendReplyText(ctx, chat, in, active, sender.await(ctx), start, detail)
		sender.done <- result
		if result.err != nil {
			cancel()
		}
	}()
	return sender
}

func (s *duplexReplySender) await(ctx context.Context) func() (tts.DuplexStream, error) {
	return func() (tts.DuplexStream, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		select {
		case s.needed <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.ready:
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return s.stream, nil
		}
	}
}

func receiveDuplexReply(ctx context.Context, cancel context.CancelFunc, sender *duplexReplySender, stream tts.DuplexStream, format audio.Format, emit func(audio.Chunk) error, start time.Time, detail string) (speechReply, error) {
	sender.stream = stream
	openTime := time.Since(start)
	close(sender.ready)
	defer func() {
		if closeErr := stream.Close(); closeErr != nil {
			log.Warn().Err(closeErr).Msg("close duplex TTS stream")
		}
	}()
	limit := maxVoiceAudioBytes
	if IsDeviceReply(ctx) {
		limit = 0
	}
	firstAudio, receiveErr := receiveObservedReplyAudio(ctx, stream, format, limit, emit, start, detail)
	if receiveErr != nil {
		cancel()
	}
	result := <-sender.done
	logDuplexReplyTiming(result, openTime, firstAudio, time.Since(start))
	return result, replyStreamError(result.err, receiveErr)
}

func logDuplexReplyTiming(result speechReply, openTime, firstAudio, total time.Duration) {
	log.Info().Int64("tts_open_ms", openTime.Milliseconds()).
		Int64("llm_first_text_ms", result.firstText.Milliseconds()).
		Int64("tts_first_text_sent_ms", result.input.firstSent.Milliseconds()).
		Int64("tts_first_punctuation_sent_ms", result.input.firstPunctuation.Milliseconds()).
		Int64("llm_done_ms", result.input.modelDone.Milliseconds()).
		Int64("tts_input_closed_ms", result.input.inputClosed.Milliseconds()).
		Int("tts_first_send_runes", result.input.firstRunes).
		Int("tts_text_sends", result.input.sends).
		Int("llm_reply_runes", utf8.RuneCountInString(result.reply)).Int("tts_input_runes", result.input.runes).
		Bool("tts_first_send_waiting", result.input.firstWasWaiting).
		Int64("first_audio_bytes_ms", firstAudio.Milliseconds()).
		Int64("total_ms", total.Milliseconds()).Msg("demo voice reply timing")
}

func receiveObservedReplyAudio(ctx context.Context, stream tts.DuplexStream, format audio.Format, limit int, emit func(audio.Chunk) error, start time.Time, detail string) (time.Duration, error) {
	var firstAudio time.Duration
	var audioBytes, audioChunks int
	audioStage := startExecutionStage(ctx, "audio", "TTS audio stream", detail)
	receiveErr := receiveReplyAudio(ctx, stream, format, limit, func(chunk audio.Chunk) error {
		if err := reportDeviceReplyProgress(ctx); err != nil {
			return err
		}
		if firstAudio == 0 {
			firstAudio = time.Since(start)
			audioStage.firstOutput()
		}
		audioBytes += len(chunk.Data)
		audioChunks++
		return emit(chunk)
	})
	audioStage.finish(fmt.Sprintf("Audio format: %s\nSample rate: %d Hz\nChannels: %d\nAudio bytes: %d\nAudio chunks: %d", AudioMIME(format), format.SampleRate, format.Channels, audioBytes, audioChunks), receiveErr)
	return firstAudio, receiveErr
}

// speechRequestDetail records the allowlisted SDK request, not secrets,
// provider-native credentials, or claims about the actual acoustic effect.
func speechRequestDetail(provider string, duplex tts.DuplexSynthesizer, req tts.DuplexRequest, expressive bool) string {
	modelName := "not reported"
	if capabilities, ok := duplex.(tts.CapabilityProvider); ok {
		if name := capabilities.Capabilities().Model; name != "" {
			modelName = name
		}
	}
	textFormat := req.TextFormat
	if textFormat == "" {
		textFormat = tts.TextPlain
	}
	return fmt.Sprintf("Provider: %s\nModel: %s\nVoice: %s\nExpressive: %t\nText format: %s\nAudio format: %s\nSample rate: %d Hz\nChannels: %d\nSpeed: provider default\nInstruction: not set\nProvider options: not set",
		provider, modelName, req.Voice, expressive, textFormat, AudioMIME(req.Format), req.Format.SampleRate, req.Format.Channels)
}

func replyStreamError(sendErr, receiveErr error) error {
	if sendErr != nil && (receiveErr == nil || errors.Is(receiveErr, context.Canceled) || errors.Is(receiveErr, tts.ErrStreamClosed)) {
		return sendErr
	}
	return receiveErr
}

func sendReplyText(ctx context.Context, chat *ChatUsecase, in ChatInput, active domain.PublishedDeviceConfig, awaitStream func() (tts.DuplexStream, error), start time.Time, detail string) speechReply {
	var pending string
	timing := speechInputTiming{observeSpokenText: spokenTextObserverFrom(ctx)}
	var stream tts.DuplexStream
	var submitted strings.Builder
	stage := startExecutionStage(ctx, "audio", "TTS submitted text", detail)
	send := func(text string, waiting bool) error {
		// The SDK rejects whitespace-only fragments. Keep them until the
		// next spoken fragment without leaking Markdown syntax to TTS.
		pending += text
		if strings.TrimSpace(pending) == "" {
			return nil
		}
		if stream == nil {
			var openErr error
			stream, openErr = awaitStream()
			if openErr != nil {
				return openErr
			}
		}
		if timing.sends == 0 {
			if err := NotifySpeechStart(ctx); err != nil {
				return err
			}
		}
		if err := stream.SendText(ctx, pending); err != nil {
			return fmt.Errorf("send duplex TTS text: %w", err)
		}
		if err := reportDeviceReplyProgress(ctx); err != nil {
			return err
		}
		submitted.WriteString(pending)
		if timing.sends == 0 {
			stage.firstOutput()
		}
		timing.recordSend(pending, time.Since(start), waiting)
		pending = ""
		if waiting {
			return flushWaitingText(ctx, stream)
		}
		return nil
	}
	result := runSpeechReply(ctx, chat, in, active, send, start)
	timing.modelDone = result.input.modelDone
	if result.err == nil && stream == nil && result.deviceControls > 0 && strings.TrimSpace(result.reply) == "" {
		result.err = ctx.Err()
	} else {
		result.err = closeSpeechInput(ctx, stream, &timing, start, result.err)
	}
	stage.finish(submitted.String(), result.err)
	result.input = timing
	return result
}

func runSpeechReply(ctx context.Context, chat *ChatUsecase, in ChatInput, active domain.PublishedDeviceConfig, send func(string, bool) error, start time.Time) speechReply {
	textStage := startExecutionStage(ctx, "audio", "Spoken reply text", "")
	var firstText time.Duration
	filter := newSpeechTextFilter()
	markText := func(text string) {
		if firstText == 0 && strings.TrimSpace(text) != "" {
			firstText = time.Since(start)
			textStage.firstOutput()
		}
	}
	if in.expressive {
		in.controlReply = newExpressiveControlOutput(send, markText)
	} else {
		// Even a voice with no enabled controls must discard unsupported markers.
		in.controlReply = &controlReplyOutput{
			emit: func(event control.Event) error {
				markText(event.Value)
				return send(filter.Write(event.Value), false)
			},
			finish: func() error { return nil },
		}
	}
	in.deviceControls.attach(ctx, in.controlReply)
	reply, scope, err := runChatWithToolFeedback(ctx, chat, in, active, func(text string) error {
		if in.expressive {
			text = speech.LiteralText(spokenText(text))
		}
		return send(text, true)
	}, nil)
	modelDone := time.Since(start)
	textStage.finish("", err)
	if err == nil && !in.expressive {
		err = send(filter.Finish(), false)
	}
	return speechReply{reply: reply, scope: scope, err: err, firstText: firstText, input: speechInputTiming{modelDone: modelDone}, deviceControls: in.deviceControls.count()}
}

func closeSpeechInput(ctx context.Context, stream tts.DuplexStream, timing *speechInputTiming, start time.Time, err error) error {
	if err != nil {
		return err
	}
	if stream == nil {
		return apperr.NewBadRequest("voice reply contains no spoken text")
	}
	if closeErr := stream.CloseSend(ctx); closeErr != nil {
		return fmt.Errorf("finish duplex TTS input: %w", closeErr)
	}
	timing.inputClosed = time.Since(start)
	return reportDeviceReplyProgress(ctx)
}

// flushWaitingText submits a short waiting phrase on providers that buffer
// incremental text (e.g. Seed-TTS 3.0), without closing the duplex session.
func flushWaitingText(ctx context.Context, stream tts.DuplexStream) error {
	finish := observeStage(ctx, "audio", "TTS waiting prompt")
	if flusher, ok := stream.(interface{ Flush(context.Context) error }); ok {
		if err := flusher.Flush(ctx); err != nil {
			err = fmt.Errorf("flush duplex TTS waiting text: %w", err)
			finish(err)
			return err
		}
	}
	finish(nil)
	return nil
}

// runChatWithToolFeedback closes the turn-local feedback gate before the
// caller flushes and closes the one TTS stream.
func runChatWithToolFeedback(ctx context.Context, chat *ChatUsecase, in ChatInput, active domain.PublishedDeviceConfig, send, emit func(string) error) (string, memory.Scope, error) {
	feedback := &voiceToolFeedback{ctx: ctx, send: send}
	chatCtx := context.WithValue(ctx, toolFeedbackKey{}, feedback)
	plainEmit := func(delta string) error {
		return feedback.reply(ctx, strings.TrimSpace(delta), func() error { return emit(delta) })
	}
	if in.controlReply != nil {
		// Control events and message-end flushes share the same serialization
		// gate as waiting phrases. Preview sees only decoded text.
		serializeControlReply(ctx, feedback, in.controlReply)
		plainEmit = nil
	}
	reply, scope, err := chat.runChat(chatCtx, in, active, plainEmit)
	feedbackErr := feedback.finish()
	if err == nil {
		err = feedbackErr
	}
	return reply, scope, err
}

func serializeControlReply(ctx context.Context, feedback *voiceToolFeedback, output *controlReplyOutput) {
	emit, finish := output.emit, output.finish
	output.emit = func(event control.Event) error {
		var text string
		if event.Kind == control.Text || event.Kind == control.Sound || isDeviceControl(event) {
			text = strings.TrimSpace(event.Value)
		}
		return feedback.reply(ctx, text, func() error { return emit(event) })
	}
	output.finish = func() error { return feedback.reply(ctx, "", finish) }
}

func receiveReplyAudio(ctx context.Context, stream tts.DuplexStream, format audio.Format, limit int, emit func(audio.Chunk) error) error {
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk, err := stream.Recv(ctx)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("receive duplex TTS audio: %w", err)
		}
		total += int64(len(chunk.Data))
		if chunk.Format != format || (limit > 0 && total > int64(limit)) {
			return apperr.NewBadRequest("invalid or oversized audio from TTS")
		}
		if len(chunk.Data) > 0 {
			if err := emit(chunk); err != nil {
				return err
			}
		}
	}
	if total == 0 {
		return apperr.New(apperr.ErrInternalServer, "TTS returned empty audio")
	}
	return nil
}
