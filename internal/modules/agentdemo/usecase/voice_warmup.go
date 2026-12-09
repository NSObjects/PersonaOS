package usecase

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/NSObjects/go-speech/tts"
	"github.com/rs/zerolog/log"
)

const ttsWarmupTimeout = 2 * time.Second

type ttsWarmer interface {
	Warmup(context.Context, string, int) error
}

// StartTTSWarmup prepares at most one idle connection, never a synthesis
// session. The caller must stop it before releasing its request snapshot.
// Preparation is best effort and does not gate recognition or reply.
func (u *VoiceUsecase) StartTTSWarmup(ctx context.Context, deviceTypeID int64) func() {
	if u == nil || u.configs == nil || ctx == nil || ctx.Err() != nil || deviceTypeID <= 0 {
		return func() {}
	}
	runCtx, cancel := context.WithTimeout(ctx, ttsWarmupTimeout)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		u.warmTTS(runCtx, deviceTypeID)
	}()
	return sync.OnceFunc(func() {
		cancel()
		<-done
	})
}

func (u *VoiceUsecase) warmTTS(ctx context.Context, deviceTypeID int64) {
	// Read device configuration before borrowing a generation so it is not
	// pinned while waiting on the catalog. Never trigger a provider refresh.
	active, err := u.configs.Get(ctx, deviceTypeID)
	if err != nil || active.Voice == nil || !active.Voice.Enabled || ctx.Err() != nil {
		return
	}
	factory, release := u.warmupFactory()
	defer release()
	if factory == nil || ctx.Err() != nil {
		return
	}
	client, err := factory(active.Voice.Provider)
	if err != nil {
		return
	}
	warmer, voice, ok := warmupTarget(client, active.Voice.Reference)
	if !ok || ctx.Err() != nil {
		return
	}
	start := time.Now()
	err = warmer.Warmup(ctx, voice, 1)
	if err != nil {
		log.Debug().Str("provider", active.Voice.Provider).Dur("elapsed", time.Since(start)).
			Interface("execution_failure", DescribeExecutionFailure(err, "", "tts_warmup")).Msg("TTS warmup skipped or failed")
		return
	}
	log.Debug().Str("provider", active.Voice.Provider).Dur("elapsed", time.Since(start)).Msg("TTS warmup completed")
}

// warmupFactory uses the static or already-pinned factory directly. A dynamic
// runtime must opt in to a separate nonblocking lease; Snapshot is not a fallback.
func (u *VoiceUsecase) warmupFactory() (VoiceSynthFactory, func()) {
	noop := func() {}
	if u.runtime == nil {
		return u.newSynth, noop
	}
	if u.warmupRuntime == nil {
		return nil, noop
	}
	runtime, ok := u.warmupRuntime()
	if !ok {
		return nil, noop
	}
	if runtime.Release == nil {
		runtime.Release = noop
	}
	return runtime.Factory, runtime.Release
}

func warmupTarget(client tts.Client, voice string) (ttsWarmer, string, bool) {
	capable, ok := client.(tts.CapabilityProvider)
	if !ok {
		return nil, "", false
	}
	pool := capable.Capabilities().Pool
	if !pool.Supported || !pool.Enabled || !pool.Warmup || !pool.Duplex {
		return nil, "", false
	}
	warmer, ok := client.(ttsWarmer)
	if !ok {
		return nil, "", false
	}
	if !pool.VoiceSpecific {
		voice = ""
	} else if strings.TrimSpace(voice) == "" {
		return nil, "", false
	}
	return warmer, voice, true
}
