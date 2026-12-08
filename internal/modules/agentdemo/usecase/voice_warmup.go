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
	snapshot, release, err := u.Snapshot(ctx)
	if err != nil {
		return
	}
	defer release()
	if snapshot.newSynth == nil {
		return
	}
	active, err := snapshot.configs.Get(ctx, deviceTypeID)
	if err != nil || active.Voice == nil || !active.Voice.Enabled || ctx.Err() != nil {
		return
	}
	client, err := snapshot.newSynth(active.Voice.Provider)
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
