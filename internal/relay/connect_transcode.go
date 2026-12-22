package relay

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/livetranscode"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/bluenviron/gortmplib"
	"github.com/bluenviron/gortmplib/pkg/codecs"
	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtplpcm"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmpeg4audio"
	"github.com/pion/rtp"
)

// errNativeEngine marks failures originating in the in-process native engine.
// Only these errors are eligible for auto-mode fallback to FFmpeg; transport
// errors from the RTMP/RTSP target are not.
var errNativeEngine = errors.New("native transcode engine failure")

type transcodePlan struct {
	engine         string
	fallbackReason string
	degraded       []string
}

func normalizeTranscodeEngine(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return livetranscode.EngineKindFFmpeg
	}
	return s
}

// planTranscodeEngine resolves transcode_engine against the preset/platform.
// ffmpeg (default) and auto never return an error: auto falls back to FFmpeg
// with a visible reason when the native engine is unsupported. Strict native
// returns a permanent error listing the unsupported capability reasons.
func planTranscodeEngine(requested string, preset ResolvedPreset, arch string) (transcodePlan, error) {
	switch requested {
	case "", livetranscode.EngineKindFFmpeg:
		return transcodePlan{engine: livetranscode.EngineKindFFmpeg}, nil
	case livetranscode.EngineKindAuto, livetranscode.EngineKindNative:
		caps := livetranscode.CheckNativeCapabilityForArch(relayPresetToLT(preset), arch)
		if caps.Supported {
			return transcodePlan{
				engine:   livetranscode.EngineKindNative,
				degraded: append([]string(nil), caps.Degraded...),
			}, nil
		}
		reasons := strings.Join(caps.Reasons, ", ")
		if requested == livetranscode.EngineKindAuto {
			return transcodePlan{
				engine:         livetranscode.EngineKindFFmpeg,
				fallbackReason: reasons,
			}, nil
		}
		return transcodePlan{}, fmt.Errorf("%w: native transcode unsupported: %s", errPermanent, reasons)
	default:
		return transcodePlan{}, fmt.Errorf("%w: invalid transcode_engine %q", errPermanent, requested)
	}
}

func (t *PushTarget) transcodeArchitecture() string {
	if t.transcodeArch != "" {
		return t.transcodeArch
	}
	return runtime.GOARCH
}

func (t *PushTarget) recordEngineMetric(engine, result string) {
	if t.metrics != nil {
		t.metrics.RecordRelayTranscodeEngine(engine, result)
	}
}

func (t *PushTarget) recordFallbackMetric(reason string) {
	if t.metrics != nil {
		t.metrics.RecordRelayTranscodeFallback(fallbackCategory(reason))
	}
}

func fallbackCategory(reason string) string {
	r := strings.ToLower(strings.TrimSpace(reason))
	switch {
	case r == "":
		return "unknown"
	case strings.Contains(r, "profile_high"):
		return "profile_high"
	case strings.Contains(r, "unsupported_arch"):
		return "unsupported_arch"
	case strings.Contains(r, "resolution_not_even"):
		return "resolution_not_even"
	case strings.Contains(r, "invalid_resolution"):
		return "invalid_resolution"
	case strings.Contains(r, "resolution_too_large"):
		return "resolution_too_large"
	case strings.Contains(r, "invalid_framerate"):
		return "invalid_framerate"
	case strings.Contains(r, "invalid_bitrate"):
		return "invalid_bitrate"
	case strings.Contains(r, "invalid_gop"):
		return "invalid_gop"
	case strings.Contains(r, "queue full"):
		return "input_queue_full"
	case strings.Contains(r, "unsupported bitstream"):
		return "unsupported_bitstream"
	case strings.Contains(r, "resolution changed"):
		return "resolution_changed"
	case strings.Contains(r, "color range changed"):
		return "color_range_changed"
	case strings.Contains(r, "malformed nal"):
		return "malformed_nal"
	case strings.Contains(r, "param sets"):
		return "param_sets_timeout"
	default:
		return "native_runtime"
	}
}

// connectWithTranscode applies engine selection, records fallback observability
// and executes the engine-specific connection callback. In auto mode a native
// engine failure (marked errNativeEngine) triggers one immediate FFmpeg retry;
// strict native mode surfaces the failure as a permanent target error.
func (t *PushTarget) connectWithTranscode(
	ctx context.Context,
	resolved ResolvedPreset,
	requested string,
	run func(context.Context, transcodePlan) error,
) error {
	requested = normalizeTranscodeEngine(requested)
	plan, err := planTranscodeEngine(requested, resolved, t.transcodeArchitecture())
	if err != nil {
		msg := err.Error()
		t.setStatus(StatusError, msg)
		return err
	}
	t.setFallbackReason(plan.fallbackReason)
	if plan.fallbackReason != "" {
		t.recordEngineMetric(livetranscode.EngineKindFFmpeg, "fallback")
		t.recordFallbackMetric(plan.fallbackReason)
		engineLogger.Info("relay transcode engine selected (capability fallback)",
			"camera_id", t.CameraID, "target_id", t.Config.ID,
			"requested", requested, "engine", plan.engine, "reason", plan.fallbackReason)
	}

	if plan.engine != livetranscode.EngineKindNative {
		return run(ctx, plan)
	}

	err = run(ctx, plan)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if !errors.Is(err, errNativeEngine) {
		return err
	}

	if requested == livetranscode.EngineKindAuto {
		reason := strings.TrimPrefix(err.Error(), errNativeEngine.Error()+": ")
		t.setFallbackReason(reason)
		t.recordEngineMetric(livetranscode.EngineKindFFmpeg, "fallback")
		t.recordFallbackMetric(reason)
		engineLogger.Warn("native transcode failed, falling back to FFmpeg",
			"camera_id", t.CameraID, "target_id", t.Config.ID, "reason", reason)
		return run(ctx, transcodePlan{engine: livetranscode.EngineKindFFmpeg})
	}

	// Strict native mode: no FFmpeg fallback by design (tests/diagnostics).
	msg := err.Error()
	t.setStatus(StatusError, msg)
	return fmt.Errorf("%w: %w", errPermanent, err)
}

func (t *PushTarget) buildTranscodeEngine(plan transcodePlan, resolved ResolvedPreset, encoderType livetranscode.EncoderType) (livetranscode.Engine, error) {
	cfg := livetranscode.TranscoderConfig{
		InputCodec:  livetranscode.CodecH265,
		EncoderType: encoderType,
		FFmpegPath:  t.ffmpegPath,
		Preset:      relayPresetToLT(resolved),
		HardwareCap: t.hardwareCap,
	}
	if plan.engine == livetranscode.EngineKindNative && t.codecInfoProvider != nil {
		cfg.ParamSetSource = func() (vps, sps, pps []byte) {
			ci := t.codecInfoProvider()
			if ci.IsH264 {
				return nil, nil, nil
			}
			return ci.VPS, ci.SPS, ci.PPS
		}
	}
	var eng livetranscode.Engine
	var err error
	if t.engineFactory != nil {
		eng, err = t.engineFactory(plan.engine, cfg)
	} else if plan.engine == livetranscode.EngineKindNative {
		eng, err = livetranscode.NewNativeTranscoder(cfg)
	} else {
		eng = livetranscode.NewFFmpegEngine(cfg)
	}
	if err != nil {
		return nil, err
	}
	// RTSP H.265 cameras often carry VPS/SPS/PPS only in the SDP; seed the
	// native decoder with the source codec snapshot so in-band parameter sets
	// are not required before the first IDR.
	if seeder, ok := eng.(livetranscode.ParamSetSeeder); ok && t.codecInfoProvider != nil {
		ci := t.codecInfoProvider()
		if !ci.IsH264 && len(ci.SPS) > 0 && len(ci.PPS) > 0 {
			seeder.SeedParameterSets(ci.VPS, ci.SPS, ci.PPS)
		}
	}
	return eng, nil
}

// waitForEngineParams polls the engine's parameter sets until SPS/PPS arrive,
// the timeout expires, or the engine exits. It deliberately does not drain
// Output, so the first IDR access unit is preserved for the streaming loop.
func waitForEngineParams(ctx context.Context, eng livetranscode.Engine, timeout time.Duration) (livetranscode.ParamSets, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	check := func() (livetranscode.ParamSets, bool) {
		ps := eng.ParamSets()
		return ps, len(ps.SPS) > 0 && len(ps.PPS) > 0
	}
	if ps, ok := check(); ok {
		return ps, nil
	}
	for {
		select {
		case <-ctx.Done():
			return livetranscode.ParamSets{}, ctx.Err()
		case <-timer.C:
			if ps, ok := check(); ok {
				return ps, nil
			}
			return livetranscode.ParamSets{}, fmt.Errorf("timed out after %v waiting for transcoder SPS/PPS", timeout)
		case <-eng.Done():
			if ps, ok := check(); ok {
				return ps, nil
			}
			if err := eng.Err(); err != nil {
				return livetranscode.ParamSets{}, err
			}
			return livetranscode.ParamSets{}, fmt.Errorf("transcoder output channel closed while waiting for params")
		case <-ticker.C:
			if ps, ok := check(); ok {
				return ps, nil
			}
		}
	}
}

func engineTerminalError(eng livetranscode.Engine, engineKind string) error {
	if err := eng.Err(); err != nil {
		if engineKind == livetranscode.EngineKindNative {
			return fmt.Errorf("%w: %w", errNativeEngine, err)
		}
		return fmt.Errorf("transcoder exited: %w", err)
	}
	if engineKind == livetranscode.EngineKindNative {
		return fmt.Errorf("%w: native engine exited before cancel", errNativeEngine)
	}
	return fmt.Errorf("transcoder output channel closed")
}

func wrapEngineErr(engineKind string, format string, args ...any) error {
	err := fmt.Errorf(format, args...)
	if engineKind == livetranscode.EngineKindNative {
		return fmt.Errorf("%w: %w", errNativeEngine, err)
	}
	return err
}

// --- Transcode relay path ---

// connectRTMPWithTranscode transcodes H.265→H.264 via the selected engine
// (FFmpeg or native) and pushes to the RTMP target. Audio is passed through
// unchanged (same as normal path).
func (t *PushTarget) connectRTMPWithTranscode(ctx context.Context) error {
	resolved := t.presetRegistry.Resolve(t.Config)
	return t.connectWithTranscode(ctx, resolved, t.Config.TranscodeEngine, func(ctx context.Context, plan transcodePlan) error {
		return t.connectRTMPWithTranscodeEngine(ctx, resolved, plan)
	})
}

func (t *PushTarget) connectRTMPWithTranscodeEngine(ctx context.Context, resolved ResolvedPreset, plan transcodePlan) error {
	encoderType := livetranscode.EncoderAuto
	if t.Config.TranscodePolicy == "force_sw" {
		encoderType = livetranscode.EncoderSW
	}
	eng, err := t.buildTranscodeEngine(plan, resolved, encoderType)
	if err != nil {
		return wrapEngineErr(plan.engine, "transcoder init: %w", err)
	}
	active := &activeTranscodeState{
		engine:     eng,
		engineType: plan.engine,
		degraded:   append([]string(nil), plan.degraded...),
	}
	t.activeTranscoder.Store(active)
	defer t.activeTranscoder.Store(nil)

	t.setStatus(StatusConnecting, "starting transcoder")
	if err := eng.Start(ctx); err != nil {
		return wrapEngineErr(plan.engine, "transcoder start: %w", err)
	}
	t.recordEngineMetric(plan.engine, "started")
	defer func() { _ = eng.Stop() }()

	// Subscribe to source hub — feed H.265 frames to the transcoder NOW so it
	// has input data before we wait for SPS/PPS output.
	consumerID := "relay-rtmp-tc-" + t.Config.ID
	cbErr := make(chan error, 1)
	if err := t.hub.Subscribe(consumerID, func(pts int64, au [][]byte) {
		if werr := eng.WriteInput(pts, au); werr != nil {
			werr = wrapEngineErr(plan.engine, "transcoder write input: %w", werr)
			select {
			case cbErr <- werr:
			default:
			}
		}
	}); err != nil {
		return err
	}
	defer t.hub.Unsubscribe(consumerID)

	// Start thermal monitoring for temperature reporting. Exit on ctx.Done or
	// thermalDone even when no thermal zones exist (the monitor channel is
	// never closed in that no-op case).
	thermalMonitor := livetranscode.NewThermalMonitor(85)
	thermalCh := thermalMonitor.Start(ctx)
	thermalDone := make(chan struct{})
	defer close(thermalDone)
	defer thermalMonitor.Stop()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-thermalDone:
				return
			case evt, ok := <-thermalCh:
				if !ok {
					return
				}
				t.latestTemperatureC.Store(int64(evt.Temperature))
			}
		}
	}()

	// Wait for first output AU — we need the transcoder's SPS/PPS for the
	// H.264 track init. The hub subscription above is already feeding H.265
	// frames, so the engine will produce H.264 output including SPS/PPS.
	ps, err := waitForEngineParams(ctx, eng, 15*time.Second)
	if err != nil {
		return wrapEngineErr(plan.engine, "transcoder param sets: %w", err)
	}

	engineLogger.Info("transcoder ready, engaging RTMP relay (transcoded)",
		"camera_id", t.CameraID, "target_id", t.Config.ID,
		"engine", plan.engine, "encoder", eng.EncoderName(), "preset", resolved.Name,
		"degraded", plan.degraded)

	// Parse target URL.
	t.setStatus(StatusConnecting, "connecting to RTMP target")
	u, err := url.Parse(t.Config.URL)
	if err != nil || (u.Scheme != "rtmp" && u.Scheme != "rtmps") {
		t.setStatus(StatusError, "invalid RTMP url")
		return errPermanent
	}

	// Build H.264 video track using transcoder's SPS/PPS (not source).
	videoTrack := &gortmplib.Track{Codec: &codecs.H264{
		SPS: append([]byte(nil), ps.SPS...),
		PPS: append([]byte(nil), ps.PPS...),
	}}

	// Audio setup — identical to normal RTMP path.
	silentCtx, silentCancel := context.WithCancel(ctx)
	defer silentCancel()

	var (
		audioTrack *gortmplib.Track
		audioSubID string
		g711Track  *gortmplib.Track
		g711SubID  string
		silentCh   <-chan []byte
	)

	if t.codecInfoProvider != nil {
		ci := t.codecInfoProvider()
		switch ci.AudioCodec {
		case "aac":
			asc := parseASC(ci.AudioConfig)
			if asc != nil {
				audioTrack = &gortmplib.Track{Codec: &codecs.MPEG4Audio{Config: asc}}
				audioSubID = "relay-rtmp-tc-" + t.Config.ID + "-audio"
				engineLogger.Info("relay target adding AAC audio track (transcode)",
					"camera_id", t.CameraID, "target_id", t.Config.ID,
					"sample_rate", asc.SampleRate, "channels", asc.ChannelCount)
			}

		case "g711":
			isMULaw, _ := parseG711Config(ci.AudioConfig)
			ch := ci.AudioChannels
			if ch <= 0 {
				ch = 1
			}
			g711Track = &gortmplib.Track{Codec: &codecs.G711{MULaw: isMULaw, ChannelCount: ch}}
			g711SubID = "relay-rtmp-tc-" + t.Config.ID + "-g711"
			engineLogger.Info("relay target adding G.711 audio track (transcode)",
				"camera_id", t.CameraID, "target_id", t.Config.ID, "mu_law", isMULaw)

		default:
			gen := NewSilenceAACGenerator()
			emitter := NewBufferAwareSilenceEmitter(gen)
			asc := parseASC(emitter.AudioConfig())
			if asc != nil {
				audioTrack = &gortmplib.Track{Codec: &codecs.MPEG4Audio{Config: asc}}
				silentCh = emitter.Start(silentCtx)
				engineLogger.Info("relay target adding silent AAC track (no source audio, transcode)",
					"camera_id", t.CameraID, "target_id", t.Config.ID)
			}
		}
	}

	tracks := []*gortmplib.Track{videoTrack}
	if audioTrack != nil {
		tracks = append(tracks, audioTrack)
	}
	if g711Track != nil {
		tracks = append(tracks, g711Track)
	}

	// Connect RTMP and initialize writer.
	client := &gortmplib.Client{URL: u, Publish: true}
	if err := client.Initialize(ctx); err != nil {
		return err
	}
	defer client.Close()

	writer := &gortmplib.Writer{Conn: client, Tracks: tracks}
	if err := writer.Initialize(); err != nil {
		return err
	}

	// Prepare streaming loop state.
	start := time.Now()

	// Audio subscriptions — AAC passthrough.
	if audioSubID != "" {
		if err := t.hub.SubscribeAudio(audioSubID, func(pts int64, codec model.AudioCodec, data []byte) {
			if codec != model.AudioAAC {
				return
			}
			d := durationFromPTS(pts)
			if d < 0 {
				d = 0
			}
			if werr := writer.WriteMPEG4Audio(audioTrack, d, data); werr != nil {
				select {
				case cbErr <- werr:
				default:
				}
			} else {
				t.bytesSent.Add(int64(len(data)))
			}
		}); err != nil {
			return err
		}
		defer t.hub.UnsubscribeAudio(audioSubID)
	}

	// G.711 passthrough.
	if g711SubID != "" {
		if err := t.hub.SubscribeAudio(g711SubID, func(pts int64, codec model.AudioCodec, data []byte) {
			if !isG711Codec(codec) {
				return
			}
			d := durationFromPTS(pts)
			if d < 0 {
				d = 0
			}
			if werr := writer.WriteG711(g711Track, d, data); werr != nil {
				select {
				case cbErr <- werr:
				default:
				}
			} else {
				t.bytesSent.Add(int64(len(data)))
			}
		}); err != nil {
			return err
		}
		defer t.hub.UnsubscribeAudio(g711SubID)
	}

	// Silent AAC fallback goroutine.
	if silentCh != nil {
		go func() {
			for frame := range silentCh {
				d := time.Since(start)
				if d < 0 {
					d = 0
				}
				if werr := writer.WriteMPEG4Audio(audioTrack, d, frame); werr != nil {
					select {
					case cbErr <- werr:
					default:
					}
				} else {
					t.bytesSent.Add(int64(len(frame)))
				}
			}
		}()
	}

	// Main streaming loop: transcoder output → RTMP writer.
	t.setStatus(StatusStreaming, "")
	engineLogger.Info("relay target streaming (transcoded)",
		"camera_id", t.CameraID, "target_id", t.Config.ID,
		"protocol", "rtmp", "url", t.Config.URL, "engine", plan.engine, "encoder", eng.EncoderName())

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case tau, ok := <-eng.Output():
			if !ok {
				return engineTerminalError(eng, plan.engine)
			}
			d := durationFromPTS(tau.PTS)
			if d < 0 {
				d = 0
			}
			if werr := writer.WriteH264(videoTrack, d, d, tau.AU); werr != nil {
				return werr
			}
			var n int64
			for _, nalu := range tau.AU {
				n += int64(len(nalu))
			}
			t.bytesSent.Add(n)
		case <-eng.Done():
			return engineTerminalError(eng, plan.engine)
		case err := <-cbErr:
			return err
		}
	}
}

// connectRTSPWithTranscode transcodes H.265→H.264 via the selected engine and
// pushes to the RTSP target. Audio is passed through unchanged.
func (t *PushTarget) connectRTSPWithTranscode(ctx context.Context) error {
	resolved := t.presetRegistry.Resolve(t.Config)
	return t.connectWithTranscode(ctx, resolved, t.Config.TranscodeEngine, func(ctx context.Context, plan transcodePlan) error {
		return t.connectRTSPWithTranscodeEngine(ctx, resolved, plan)
	})
}

func (t *PushTarget) connectRTSPWithTranscodeEngine(ctx context.Context, resolved ResolvedPreset, plan transcodePlan) error {
	encoderType := livetranscode.EncoderAuto
	if t.Config.TranscodePolicy == "force_sw" {
		encoderType = livetranscode.EncoderSW
	}
	eng, err := t.buildTranscodeEngine(plan, resolved, encoderType)
	if err != nil {
		return wrapEngineErr(plan.engine, "transcoder init: %w", err)
	}
	active := &activeTranscodeState{
		engine:     eng,
		engineType: plan.engine,
		degraded:   append([]string(nil), plan.degraded...),
	}
	t.activeTranscoder.Store(active)
	defer t.activeTranscoder.Store(nil)

	t.setStatus(StatusConnecting, "starting transcoder")
	if err := eng.Start(ctx); err != nil {
		return wrapEngineErr(plan.engine, "transcoder start: %w", err)
	}
	t.recordEngineMetric(plan.engine, "started")
	defer func() { _ = eng.Stop() }()

	// Subscribe to source hub — feed H.265 frames to transcoder NOW so it has
	// input data before we wait for SPS/PPS output.
	consumerID := "relay-rtsp-tc-" + t.Config.ID
	cbErr := make(chan error, 1)
	if err := t.hub.Subscribe(consumerID, func(pts int64, au [][]byte) {
		if werr := eng.WriteInput(pts, au); werr != nil {
			werr = wrapEngineErr(plan.engine, "transcoder write input: %w", werr)
			select {
			case cbErr <- werr:
			default:
			}
		}
	}); err != nil {
		return err
	}
	defer t.hub.Unsubscribe(consumerID)

	// Start thermal monitoring for temperature reporting. Exit on ctx.Done or
	// thermalDone even when no thermal zones exist (the monitor channel is
	// never closed in that no-op case).
	thermalMonitor := livetranscode.NewThermalMonitor(85)
	thermalCh := thermalMonitor.Start(ctx)
	thermalDone := make(chan struct{})
	defer close(thermalDone)
	defer thermalMonitor.Stop()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-thermalDone:
				return
			case evt, ok := <-thermalCh:
				if !ok {
					return
				}
				t.latestTemperatureC.Store(int64(evt.Temperature))
			}
		}
	}()

	// Wait for first output AU to extract SPS/PPS from transcoder.
	ps, err := waitForEngineParams(ctx, eng, 15*time.Second)
	if err != nil {
		return wrapEngineErr(plan.engine, "transcoder param sets: %w", err)
	}

	engineLogger.Info("transcoder ready, engaging RTSP relay (transcoded)",
		"camera_id", t.CameraID, "target_id", t.Config.ID,
		"engine", plan.engine, "encoder", eng.EncoderName(), "preset", resolved.Name,
		"degraded", plan.degraded)

	// Parse URL and connect RTSP.
	t.setStatus(StatusConnecting, "connecting to RTSP target")
	tcpProt := gortsplib.ProtocolTCP
	client := &gortsplib.Client{Protocol: &tcpProt, ReadTimeout: config.DefaultRTSPTimeout, WriteTimeout: config.DefaultRTSPTimeout}

	// Build H.264 video format using transcoder's SPS/PPS.
	videoForma := &format.H264{
		PayloadTyp:        96,
		SPS:               append([]byte(nil), ps.SPS...),
		PPS:               append([]byte(nil), ps.PPS...),
		PacketizationMode: 1,
	}

	// Audio media setup — identical to normal RTSP path.
	medias := []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{videoForma},
	}}

	var audioForma format.Format
	var audioMediaIdx int
	audioCodecName := ""
	if t.codecInfoProvider != nil {
		ci := t.codecInfoProvider()
		audioCodecName = ci.AudioCodec
		switch ci.AudioCodec {
		case "aac":
			asc := parseASC(ci.AudioConfig)
			if asc != nil {
				audioForma = &format.MPEG4Audio{
					PayloadTyp:       96,
					Config:           asc,
					SizeLength:       13,
					IndexLength:      3,
					IndexDeltaLength: 3,
				}
			}
		case "g711":
			isMULaw, sampleRate := parseG711Config(ci.AudioConfig)
			ch := ci.AudioChannels
			if ch <= 0 {
				ch = 1
			}
			audioForma = &format.G711{
				PayloadTyp:   0,
				MULaw:        isMULaw,
				SampleRate:   sampleRate,
				ChannelCount: ch,
			}
		}
	}

	if audioForma != nil {
		audioMediaIdx = len(medias)
		medias = append(medias, &description.Media{
			Type:    description.MediaTypeAudio,
			Formats: []format.Format{audioForma},
		})
		engineLogger.Info("RTSP relay includes audio (transcode)",
			"camera_id", t.CameraID, "target_id", t.Config.ID,
			"audio_codec", audioCodecName)
	}

	desc := &description.Session{Medias: medias}
	if err := client.StartRecording(t.Config.URL, desc); err != nil {
		return err
	}
	defer client.Close()

	// Create video RTP encoder.
	videoRtpEnc, err := videoForma.CreateEncoder()
	if err != nil {
		return err
	}
	videoMedia := desc.Medias[0]

	// Create audio RTP encoder (if configured).
	var audioRtpEnc interface{}
	var audioMedia *description.Media
	if audioForma != nil {
		switch af := audioForma.(type) {
		case *format.MPEG4Audio:
			enc, aerr := af.CreateEncoder()
			if aerr != nil {
				engineLogger.Warn("failed to create AAC RTP encoder, continuing video-only (transcode)",
					"camera_id", t.CameraID, "target_id", t.Config.ID, "error", aerr)
			} else {
				audioRtpEnc = enc
			}
		case *format.G711:
			enc, aerr := af.CreateEncoder()
			if aerr != nil {
				engineLogger.Warn("failed to create G.711 RTP encoder, continuing video-only (transcode)",
					"camera_id", t.CameraID, "target_id", t.Config.ID, "error", aerr)
			} else {
				audioRtpEnc = enc
			}
		}
		if audioRtpEnc != nil {
			audioMedia = desc.Medias[audioMediaIdx]
		}
	}

	// Audio subscription (if configured).
	if audioMedia != nil && audioRtpEnc != nil {
		audioConsumerID := consumerID + "-audio"
		if err := t.hub.SubscribeAudio(audioConsumerID, func(pts int64, _ model.AudioCodec, data []byte) {
			var pkts []*rtp.Packet
			var eerr error
			switch enc := audioRtpEnc.(type) {
			case *rtpmpeg4audio.Encoder:
				pkts, eerr = enc.Encode([][]byte{data})
			case *rtplpcm.Encoder:
				pkts, eerr = enc.Encode(data)
			}
			if eerr != nil {
				return
			}
			base := uint32(pts)
			for i, pkt := range pkts {
				if i == 0 {
					pkt.Timestamp = base
				} else {
					pkt.Timestamp = base + pkt.Timestamp
				}
				if werr := client.WritePacketRTP(audioMedia, pkt); werr != nil {
					select {
					case cbErr <- werr:
					default:
					}
					return
				}
				t.bytesSent.Add(int64(pkt.MarshalSize()))
			}
		}); err != nil {
			return err
		}
		defer t.hub.UnsubscribeAudio(audioConsumerID)
	}

	// Main streaming loop: transcoder output → RTSP RTP packets.
	t.setStatus(StatusStreaming, "")
	engineLogger.Info("relay target streaming (transcoded)",
		"camera_id", t.CameraID, "target_id", t.Config.ID,
		"protocol", "rtsp", "url", t.Config.URL, "engine", plan.engine, "encoder", eng.EncoderName())

	waitErr := make(chan error, 1)
	go func() { waitErr <- client.Wait() }()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case tau, ok := <-eng.Output():
			if !ok {
				return engineTerminalError(eng, plan.engine)
			}
			pts := uint32(tau.PTS)
			pkts, eerr := videoRtpEnc.Encode(tau.AU)
			if eerr != nil {
				continue
			}
			for i, pkt := range pkts {
				if i == 0 {
					pkt.Timestamp = pts
				} else {
					pkt.Timestamp = pts + pkt.Timestamp
				}
				if werr := client.WritePacketRTP(videoMedia, pkt); werr != nil {
					return werr
				}
				t.bytesSent.Add(int64(pkt.MarshalSize()))
			}
		case <-eng.Done():
			return engineTerminalError(eng, plan.engine)
		case err := <-cbErr:
			return err
		case err := <-waitErr:
			return err
		}
	}
}

// relayPresetToLT converts a relay.ResolvedPreset to livetranscode.ResolvedPreset.
// The structs are identical but in separate packages to avoid an import cycle.
func relayPresetToLT(p ResolvedPreset) livetranscode.ResolvedPreset {
	return livetranscode.ResolvedPreset{
		Name:             p.Name,
		GopSeconds:       p.GopSeconds,
		VideoBitrateKbps: p.VideoBitrateKbps,
		AudioBitrateKbps: p.AudioBitrateKbps,
		Resolution:       p.Resolution,
		Framerate:        p.Framerate,
		Profile:          p.Profile,
		Bframes:          p.Bframes,
	}
}
