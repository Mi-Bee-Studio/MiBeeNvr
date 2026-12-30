package livetranscode

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/slogx"
	"github.com/gen2brain/h265/hevc"
	"github.com/unitedrhino/video/h264/h264enc"
)

// NativeOptions tunes the in-process native transcode engine. Zero values
// select production defaults; tests override queue sizes and cadence bounds.
type NativeOptions struct {
	QueueSize       int
	OutputQueueSize int
	MaxDuplicateGap int // maximum frames to synthesize during one gap (default 2s worth)
	EncodeSpeed     int
	QPMin           int
	QPMax           int
	SliceCount      int
	DisableDeblock  bool
	PreferSkip      bool
	SkipSAD         bool
	// FineRateControl enables h264enc's macroblock-level fine rate control.
	// It is off by default: in video v0.3.0 it overshoots DesiredFrameBytes by
	// ~4x on 1080p synthetic motion (20.7MB vs a 5MB target for a 10s clip),
	// while frame-level rate control lands within 1% of the target bitrate.
	FineRateControl bool
}

// NativeStats exposes cumulative engine counters for logs/tests.
type NativeStats struct {
	InputAUs         int64
	DecodedPictures  int64
	EncodedFrames    int64
	DuplicatedFrames int64
	DroppedFrames    int64
	CorruptSkipped   int64
	PreSyncDropped   int64
	InputDropped     int64
	Resyncs          int64
	OutputBytes      int64
	InputQueueDepth  int64
	OutputQueueDepth int64
}

type nativeInput struct {
	pts       int64
	nals      [][]byte
	flush     bool
	flushDone chan error
}

// NativeTranscoder is the in-process pure-Go HEVC→H.264 live transcoder.
//
// Pipeline: bounded ingest queue → gen2brain/h265 streaming decode (Tag maps
// source PTS through reordering) → 8-bit 4:2:0 normalize (crop, stride, bit
// depth, chroma) → bilinear scale to preset resolution → cadence select /
// duplicate → h264enc encode → Annex-B split (SPS/PPS preserved) → timed
// output queue.
type NativeTranscoder struct {
	cfg    TranscoderConfig
	preset ResolvedPreset
	opts   NativeOptions
	cap    NativeCapability

	targetW, targetH int
	degraded         []string

	inputQ chan nativeInput
	outQ   chan TimedAccessUnit

	startMu   sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	startedAt time.Time
	started   atomic.Bool
	stopped   atomic.Bool
	failed    atomic.Bool
	// resync marks a stall recovery window: after an input-queue overflow the
	// producer drops everything until the next IRAP (which restarts the HEVC
	// reference chain) instead of failing the engine. Written by WriteInput,
	// never by the worker.
	resync atomic.Bool
	done   chan struct{}
	wg     sync.WaitGroup

	errMu sync.Mutex
	err   error

	psMu      sync.RWMutex
	paramSets ParamSets

	// Worker-owned state (never touched outside the worker goroutine).
	dec         hevc.Decoder
	nextTag     uint64
	tagPTS      map[uint64]int64
	normScratch normalizeScratch
	scaler      *yuv420Scaler
	enc         *h264enc.Encoder

	seedMu                    sync.Mutex
	seedVPS, seedSPS, seedPPS []byte
	seedFed                   bool

	srcW, srcH          int
	synced              bool
	sawParamSets        bool
	firstFullRange      bool
	haveBase            bool
	firstPTS            int64
	lastSlot            int64
	haveLast            bool
	lastY, lastU, lastV []byte

	stats nativeStatsAtomic
}

type nativeStatsAtomic struct {
	inputAUs         atomic.Int64
	decodedPictures  atomic.Int64
	encodedFrames    atomic.Int64
	duplicatedFrames atomic.Int64
	droppedFrames    atomic.Int64
	corruptSkipped   atomic.Int64
	preSyncDropped   atomic.Int64
	inputDropped     atomic.Int64
	resyncs          atomic.Int64
	outputBytes      atomic.Int64
}

func (s *nativeStatsAtomic) snapshot(t *NativeTranscoder) NativeStats {
	return NativeStats{
		InputAUs:         s.inputAUs.Load(),
		DecodedPictures:  s.decodedPictures.Load(),
		EncodedFrames:    s.encodedFrames.Load(),
		DuplicatedFrames: s.duplicatedFrames.Load(),
		DroppedFrames:    s.droppedFrames.Load(),
		CorruptSkipped:   s.corruptSkipped.Load(),
		PreSyncDropped:   s.preSyncDropped.Load(),
		InputDropped:     s.inputDropped.Load(),
		Resyncs:          s.resyncs.Load(),
		OutputBytes:      s.outputBytes.Load(),
		InputQueueDepth:  int64(len(t.inputQ)),
		OutputQueueDepth: int64(len(t.outQ)),
	}
}

// Stats returns a snapshot of the engine counters.
func (t *NativeTranscoder) Stats() NativeStats { return t.stats.snapshot(t) }

var nativeLogger = slogx.Component("livetranscode-native")

// NewNativeTranscoder validates the preset/platform and constructs the
// engine. Unsupported capability (profile=high, non-amd64, bad resolution,
// ...) is rejected here; the relay decides between failing (strict native) and
// falling back to FFmpeg (auto).
func NewNativeTranscoder(cfg TranscoderConfig) (*NativeTranscoder, error) {
	if cfg.InputCodec != CodecH265 {
		return nil, fmt.Errorf("native transcode: unsupported input codec %d", cfg.InputCodec)
	}
	nc := CheckNativeCapabilityForArch(cfg.Preset, runtime.GOARCH)
	if !nc.Supported {
		return nil, fmt.Errorf("native transcode unsupported: %s", strings.Join(nc.Reasons, ", "))
	}
	w, h, reason := parseNativeResolution(cfg.Preset.Resolution)
	if reason != "" {
		return nil, fmt.Errorf("native transcode: %s", reason)
	}

	opts := cfg.Native
	if opts.QueueSize <= 0 {
		// 90 AUs ≈ 3s at 30fps: rides over short consumer stalls (GC, host
		// scheduling) without dropping; longer stalls recover through the
		// GOP resync path in WriteInput instead of failing the engine.
		opts.QueueSize = 90
	}
	if opts.OutputQueueSize <= 0 {
		opts.OutputQueueSize = 30
	}
	if opts.MaxDuplicateGap <= 0 {
		opts.MaxDuplicateGap = cfg.Preset.Framerate * 2
		if opts.MaxDuplicateGap < 1 {
			opts.MaxDuplicateGap = 60
		}
	}
	if opts.EncodeSpeed <= 0 {
		opts.EncodeSpeed = 8
	}
	if opts.QPMin <= 0 {
		opts.QPMin = 18
	}
	if opts.QPMax <= 0 {
		opts.QPMax = 45
	}
	if opts.QPMin < 10 {
		opts.QPMin = 10
	}
	if opts.QPMax > 51 {
		opts.QPMax = 51
	}
	if opts.QPMin >= opts.QPMax {
		opts.QPMin = opts.QPMax - 1
		if opts.QPMin < 10 {
			opts.QPMin = 10
			opts.QPMax = 11
		}
	}

	degraded := make([]string, len(nc.Degraded))
	copy(degraded, nc.Degraded)

	return &NativeTranscoder{
		cfg:      cfg,
		preset:   cfg.Preset,
		opts:     opts,
		cap:      nc,
		targetW:  w,
		targetH:  h,
		degraded: degraded,
		inputQ:   make(chan nativeInput, opts.QueueSize),
		outQ:     make(chan TimedAccessUnit, opts.OutputQueueSize),
		tagPTS:   make(map[uint64]int64),
		scaler:   newYUV420Scaler(w, h),
	}, nil
}

// Start launches the worker goroutine. Start may only be called once.
func (t *NativeTranscoder) Start(ctx context.Context) error {
	t.startMu.Lock()
	defer t.startMu.Unlock()
	if t.started.Load() {
		return errors.New("native transcode: already started")
	}
	if t.stopped.Load() {
		return ErrEngineStopped
	}
	t.ctx, t.cancel = context.WithCancel(ctx)
	t.startedAt = time.Now()
	t.done = make(chan struct{})
	t.started.Store(true)
	t.wg.Add(1)
	go t.worker()
	return nil
}

// Stop cancels the worker and waits for it to exit. Safe to call repeatedly
// and before Start.
func (t *NativeTranscoder) Stop() error {
	t.startMu.Lock()
	if !t.started.Load() {
		t.startMu.Unlock()
		return nil
	}
	t.stopped.Store(true)
	cancel := t.cancel
	t.startMu.Unlock()
	if cancel != nil {
		cancel()
	}
	t.wg.Wait()
	return nil
}

// WriteInput copies one Annex-B/raw-NAL access unit into the bounded ingest
// queue. It is safe to call from the StreamHub callback goroutine: it never
// blocks. A full queue no longer fails the engine: the producer enters a GOP
// resync window (drop AUs until the next IRAP restarts the reference chain)
// and each gap is counted as a degradation. The 24h soak showed host
// scheduling pauses longer than the queue horizon happen in the wild; the
// previous fatal behavior turned each one into a mid-stream FFmpeg fallback.
func (t *NativeTranscoder) WriteInput(pts int64, au AccessUnit) error {
	if !t.started.Load() {
		return ErrNotStarted
	}
	if t.stopped.Load() || t.failed.Load() {
		return ErrEngineStopped
	}
	total := 0
	for _, n := range au {
		total += len(n)
	}
	if total == 0 {
		return fmt.Errorf("%w: empty access unit", ErrMalformedNAL)
	}
	buf := make([]byte, total)
	nals := make([][]byte, 0, len(au))
	off := 0
	for _, n := range au {
		if len(n) == 0 {
			continue
		}
		copy(buf[off:], n)
		nals = append(nals, buf[off:off+len(n):off+len(n)])
		off += len(n)
	}
	if len(nals) == 0 {
		return fmt.Errorf("%w: empty access unit", ErrMalformedNAL)
	}
	// Stall recovery gate: while resyncing, only non-VCL AUs (parameter sets,
	// SEI) and the next IRAP are admitted. Everything else would reference
	// dropped pictures and corrupt the decode chain.
	if t.resync.Load() {
		hasVCL, hasIRAP := auVCLProfile(nals)
		if hasVCL && !hasIRAP {
			t.stats.inputDropped.Add(1)
			return nil
		}
		if hasIRAP {
			select {
			case t.inputQ <- nativeInput{pts: pts, nals: nals}:
				t.stats.inputAUs.Add(1)
				t.resync.Store(false)
				nativeLogger.Info("native transcoder resynced at IRAP",
					"resyncs", t.stats.resyncs.Load())
				return nil
			default:
				// Worker still stalled: keep resyncing, retry at the next IRAP.
				t.stats.inputDropped.Add(1)
				return nil
			}
		}
		// Non-VCL AU (parameter sets / SEI): keep it so a resolution change
		// riding a stall still lands together with its IRAP. Best effort —
		// a full queue drops it and the next IRAP AU carries fresh sets.
		select {
		case t.inputQ <- nativeInput{pts: pts, nals: nals}:
			t.stats.inputAUs.Add(1)
			return nil
		default:
			t.stats.inputDropped.Add(1)
			return nil
		}
	}
	in := nativeInput{pts: pts, nals: nals}
	select {
	case t.inputQ <- in:
		t.stats.inputAUs.Add(1)
		return nil
	default:
		// Consumer stalled longer than the queue horizon. Instead of killing
		// the engine, enter GOP resync (see struct comment on resync).
		if t.resync.CompareAndSwap(false, true) {
			t.stats.resyncs.Add(1)
			nativeLogger.Warn("native transcoder input queue overflow — resyncing until next IRAP",
				"queue_size", cap(t.inputQ))
		}
		t.stats.inputDropped.Add(1)
		return nil
	}
}

// auVCLProfile reports whether the access unit carries VCL NAL units and
// whether any of them is an IRAP (random access) NAL. Parsing mirrors
// processInput: raw NAL units, forbidden zero bit + nal_unit_type in the
// first byte's low 6 bits after the single forbidden bit.
func auVCLProfile(nals [][]byte) (hasVCL, hasIRAP bool) {
	for _, n := range nals {
		if len(n) < 2 {
			continue
		}
		typ := int((n[0] >> 1) & 0x3f)
		if typ <= 31 {
			hasVCL = true
		}
		if typ >= 16 && typ <= 23 {
			hasIRAP = true
		}
	}
	return hasVCL, hasIRAP
}

// Flush drains queued inputs and the decoder's reorder buffer, encoding any
// delayed tail pictures. It blocks until the flush point is reached or ctx is
// done. Callers should consume Output concurrently.
func (t *NativeTranscoder) Flush(ctx context.Context) error {
	if !t.started.Load() {
		return ErrNotStarted
	}
	if t.stopped.Load() || t.failed.Load() {
		return ErrEngineStopped
	}
	doneCh := make(chan error, 1)
	req := nativeInput{flush: true, flushDone: doneCh}
	select {
	case t.inputQ <- req:
	case <-ctx.Done():
		return ctx.Err()
	case <-t.done:
		if err := t.Err(); err != nil {
			return err
		}
		return ErrEngineStopped
	}
	select {
	case err := <-doneCh:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-t.done:
		select {
		case err := <-doneCh:
			return err
		default:
		}
		if err := t.Err(); err != nil {
			return err
		}
		return ErrEngineStopped
	}
}

// SeedParameterSets stores out-of-band VPS/SPS/PPS NALUs (from the source
// SDP) to bootstrap the HEVC decoder before the first in-band IDR. Safe to
// call before Start (relay does) or while running before frames arrive.
func (t *NativeTranscoder) SeedParameterSets(vps, sps, pps []byte) {
	t.seedMu.Lock()
	t.seedVPS = append([]byte(nil), vps...)
	t.seedSPS = append([]byte(nil), sps...)
	t.seedPPS = append([]byte(nil), pps...)
	t.seedMu.Unlock()
}

func (t *NativeTranscoder) feedSeedParameterSets() error {
	if t.seedFed {
		return nil
	}
	t.seedMu.Lock()
	haveSeed := len(t.seedSPS) > 0 && len(t.seedPPS) > 0
	t.seedMu.Unlock()
	if !haveSeed && t.cfg.ParamSetSource != nil {
		if v, s, p := t.cfg.ParamSetSource(); len(s) > 0 && len(p) > 0 {
			t.SeedParameterSets(v, s, p)
		}
	}
	t.seedMu.Lock()
	vps, sps, pps := t.seedVPS, t.seedSPS, t.seedPPS
	t.seedMu.Unlock()
	if len(sps) == 0 || len(pps) == 0 {
		return nil
	}
	var nals [][]byte
	for _, n := range [][]byte{vps, sps, pps} {
		if len(n) >= 2 {
			nals = append(nals, n)
		}
	}
	t.sawParamSets = true
	t.seedFed = true
	return t.feedNALs(0, nals)
}

func (t *NativeTranscoder) Output() <-chan TimedAccessUnit { return t.outQ }

func (t *NativeTranscoder) ParamSets() ParamSets {
	t.psMu.RLock()
	defer t.psMu.RUnlock()
	return t.paramSets
}

func (t *NativeTranscoder) EncoderName() string { return "h264enc" }

func (t *NativeTranscoder) PresetResolution() string { return t.preset.Resolution }

func (t *NativeTranscoder) EngineType() string { return EngineKindNative }

func (t *NativeTranscoder) Degraded() []string {
	out := make([]string, len(t.degraded))
	copy(out, t.degraded)
	return out
}

func (t *NativeTranscoder) Done() <-chan struct{} {
	t.startMu.Lock()
	defer t.startMu.Unlock()
	return t.done
}

func (t *NativeTranscoder) Err() error {
	t.errMu.Lock()
	defer t.errMu.Unlock()
	return t.err
}

func (t *NativeTranscoder) fail(err error) {
	if err == nil {
		return
	}
	t.errMu.Lock()
	if t.err == nil {
		t.err = err
	}
	t.errMu.Unlock()
	t.failed.Store(true)
	t.startMu.Lock()
	cancel := t.cancel
	t.startMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (t *NativeTranscoder) worker() {
	defer t.wg.Done()
	seedErr := t.feedSeedParameterSets()
	defer func() {
		// NOTE: do not call dec.Reset() here. gen2brain/h265 frame-threaded
		// decoding may still have filter goroutines in flight when the worker
		// exits on cancellation, and Reset races inside the decoder. Let GC
		// reclaim the decoder; all pictures we handled were released.
		close(t.outQ)
		close(t.done)
		st := t.Stats()
		avgKbps := 0.0
		if elapsed := time.Since(t.startedAt).Seconds(); elapsed > 0 {
			avgKbps = float64(st.OutputBytes) * 8 / 1000 / elapsed
		}
		nativeLogger.Info("native transcode engine stopped",
			"input_aus", st.InputAUs,
			"decoded_pictures", st.DecodedPictures,
			"encoded_frames", st.EncodedFrames,
			"duplicated_frames", st.DuplicatedFrames,
			"dropped_frames", st.DroppedFrames,
			"corrupt_skipped", st.CorruptSkipped,
			"pre_sync_dropped", st.PreSyncDropped,
			"input_dropped", st.InputDropped,
			"resyncs", st.Resyncs,
			"output_bytes", st.OutputBytes,
			"avg_kbps", int(avgKbps),
			"input_queue_depth", st.InputQueueDepth,
			"output_queue_depth", st.OutputQueueDepth,
			"error", t.Err())
	}()

	if seedErr != nil {
		t.fail(seedErr)
		return
	}
	for {
		select {
		case <-t.ctx.Done():
			return
		case in := <-t.inputQ:
			if in.flush {
				err := t.flushDecoder()
				select {
				case in.flushDone <- err:
				default:
				}
				if err != nil {
					if t.Err() == nil && t.ctx.Err() == nil {
						t.fail(err)
					}
					if t.Err() != nil {
						return
					}
				}
				continue
			}
			if err := t.processInput(in); err != nil {
				if t.Err() == nil && t.ctx.Err() == nil {
					t.fail(err)
				}
				return
			}
		}
	}
}

func (t *NativeTranscoder) flushDecoder() error {
	pics := t.dec.Flush()
	for i, p := range pics {
		if err := t.handlePicture(p); err != nil {
			for _, rest := range pics[i+1:] {
				rest.Release()
			}
			return err
		}
	}
	return nil
}

func (t *NativeTranscoder) processInput(in nativeInput) error {
	hasVCL, hasIRAP, hasParamSet := false, false, false
	for _, nal := range in.nals {
		if len(nal) < 2 || nal[0]&0x80 != 0 || nal[1]&0x07 == 0 {
			return fmt.Errorf("%w: invalid NAL header", ErrMalformedNAL)
		}
		typ := int((nal[0] >> 1) & 0x3f)
		switch {
		case typ <= 31:
			hasVCL = true
			if typ >= 16 && typ <= 23 {
				hasIRAP = true
			}
		case typ == 32 || typ == 33 || typ == 34:
			hasParamSet = true
		}
	}
	if hasParamSet {
		t.sawParamSets = true
	}

	// Joining a live stream mid-GOP delivers P slices before an IDR and often
	// before VPS/SPS/PPS. Feeding those to the decoder produces a spurious
	// "invalid bitstream" fatal error. Keep parameter sets, drop non-IRAP VCL
	// access units until the first decodable IRAP arrives.
	if !t.synced && !t.seedFed {
		if err := t.feedSeedParameterSets(); err != nil {
			return err
		}
	}
	if !t.synced {
		if hasVCL && (!hasIRAP || !t.sawParamSets) {
			t.stats.preSyncDropped.Add(1)
			return t.feedParamSetsOnly(in.nals)
		}
		if !hasVCL {
			return t.feedNALs(0, in.nals)
		}
		t.synced = true
	}
	if !hasVCL {
		// Post-sync parameter-set-only access unit: feed without a PTS tag.
		return t.feedNALs(0, in.nals)
	}

	t.nextTag++
	tag := t.nextTag
	t.tagPTS[tag] = in.pts
	return t.feedNALs(tag, in.nals)
}

func (t *NativeTranscoder) feedParamSetsOnly(nals [][]byte) error {
	var ps [][]byte
	for _, nal := range nals {
		if len(nal) < 2 {
			continue
		}
		typ := int((nal[0] >> 1) & 0x3f)
		if typ == 32 || typ == 33 || typ == 34 {
			ps = append(ps, nal)
		}
	}
	if len(ps) == 0 {
		return nil
	}
	return t.feedNALs(0, ps)
}

func (t *NativeTranscoder) feedNALs(tag uint64, nals [][]byte) error {
	for _, nal := range nals {
		nu, ok := hevc.ParseNAL(nal)
		if !ok {
			return fmt.Errorf("%w: bad NAL header", ErrMalformedNAL)
		}
		if tag != 0 {
			nu.Tag = tag
		}
		pics, decodeErr := t.dec.DecodeNAL(nu)
		for i, p := range pics {
			if err := t.handlePicture(p); err != nil {
				for _, rest := range pics[i+1:] {
					rest.Release()
				}
				return err
			}
		}
		if decodeErr != nil {
			return fmt.Errorf("%w: %w", ErrUnsupportedBitstream, decodeErr)
		}
	}
	return nil
}

func (t *NativeTranscoder) handlePicture(p *hevc.Picture) error {
	if p == nil {
		return nil
	}
	defer p.Release()

	srcPTS, ok := t.tagPTS[p.Tag]
	if !ok {
		return fmt.Errorf("%w: picture tag %d has no timestamp mapping", ErrUnsupportedBitstream, p.Tag)
	}
	delete(t.tagPTS, p.Tag)
	if p.Corrupt {
		t.stats.corruptSkipped.Add(1)
		return nil
	}

	w, h := p.CropW, p.CropH
	if w <= 0 || h <= 0 {
		w, h = p.Width, p.Height
	}
	if w <= 0 || h <= 0 || w%2 != 0 || h%2 != 0 {
		return fmt.Errorf("%w: odd decoded dimensions %dx%d", ErrUnsupportedBitstream, w, h)
	}
	if t.srcW == 0 {
		t.srcW, t.srcH = w, h
		t.firstFullRange = p.FullRange
	} else if w != t.srcW || h != t.srcH {
		return fmt.Errorf("%w: %dx%d -> %dx%d", ErrResolutionChanged, t.srcW, t.srcH, w, h)
	}
	if p.FullRange != t.firstFullRange {
		return fmt.Errorf("%w: full_range %v -> %v", ErrColorRangeChanged, t.firstFullRange, p.FullRange)
	}
	t.stats.decodedPictures.Add(1)

	if !t.haveBase {
		t.haveBase = true
		t.firstPTS = srcPTS
		t.lastSlot = 0
		return t.emitPicture(p, 0, srcPTS)
	}

	rel := srcPTS - t.firstPTS
	if rel < 0 {
		rel = 0
	}
	slot := (rel*int64(t.preset.Framerate) + 45000) / 90000
	if slot <= t.lastSlot {
		t.stats.droppedFrames.Add(1)
		return nil
	}
	gap := slot - t.lastSlot
	if gap <= int64(t.opts.MaxDuplicateGap) {
		for s := t.lastSlot + 1; s < slot; s++ {
			if err := t.emitDuplicate(s); err != nil {
				return err
			}
		}
	}
	return t.emitPicture(p, slot, srcPTS)
}

func (t *NativeTranscoder) slotPTS(slot int64) int64 {
	return slot * 90000 / int64(t.preset.Framerate)
}

func (t *NativeTranscoder) emitDuplicate(slot int64) error {
	if !t.haveLast {
		return nil
	}
	view := yuvFrameView{
		y: t.lastY, u: t.lastU, v: t.lastV,
		strideY: t.targetW, strideC: t.targetW / 2,
		w: t.targetW, h: t.targetH,
	}
	t.stats.duplicatedFrames.Add(1)
	return t.encodeAndSend(view, t.slotPTS(slot), -1, true)
}

func (t *NativeTranscoder) emitPicture(p *hevc.Picture, slot, srcPTS int64) error {
	view, err := normalizePicture(p, &t.normScratch)
	if err != nil {
		return err
	}
	final := view
	if view.w != t.targetW || view.h != t.targetH {
		final = t.scaler.scale(view)
	}

	// Keep a tight copy of the encoded picture for later duplicate frames.
	if len(t.lastY) != t.targetW*t.targetH {
		t.lastY = make([]byte, t.targetW*t.targetH)
		t.lastU = make([]byte, (t.targetW/2)*(t.targetH/2))
		t.lastV = make([]byte, (t.targetW/2)*(t.targetH/2))
	}
	copyTight(t.lastY, final.y, final.strideY, t.targetW, t.targetH)
	copyTight(t.lastU, final.u, final.strideC, t.targetW/2, t.targetH/2)
	copyTight(t.lastV, final.v, final.strideC, t.targetW/2, t.targetH/2)

	if err := t.encodeAndSend(final, t.slotPTS(slot), srcPTS, false); err != nil {
		return err
	}
	t.haveLast = true
	t.lastSlot = slot
	return nil
}

func copyTight(dst, src []byte, srcStride, w, h int) {
	if srcStride == w {
		copy(dst[:w*h], src[:w*h])
		return
	}
	for y := range h {
		copy(dst[y*w:(y+1)*w], src[y*srcStride:y*srcStride+w])
	}
}

func (t *NativeTranscoder) initEncoder() error {
	gop := t.preset.GopSeconds * t.preset.Framerate
	if gop < 1 {
		gop = t.preset.Framerate * 2
	}
	profile := strings.ToLower(strings.TrimSpace(t.preset.Profile))
	cabac := profile != "baseline" && t.targetW*t.targetH >= nativeCABACMinPixels
	vbv := t.preset.VideoBitrateKbps * 1000 / 8 * 2
	if vbv < 1024 {
		vbv = 1024
	}
	fineRC := 0
	if t.opts.FineRateControl {
		fineRC = 1
	}
	enc, err := h264enc.NewEncoder(h264enc.CreateParam{
		Width:               t.targetW,
		Height:              t.targetH,
		GOP:                 gop,
		SliceCount:          t.opts.SliceCount,
		VBVSizeBytes:        vbv,
		FineRateControlFlag: fineRC,
		ConstInputFlag:      1,
		CABAC:               cabac,
		FullRange:           t.firstFullRange,
	})
	if err != nil {
		return fmt.Errorf("native h264enc init: %w", err)
	}
	enc.SetFullRange(t.firstFullRange)
	enc.SetVBVState(vbv, vbv/2)
	t.enc = enc
	return nil
}

func (t *NativeTranscoder) encodeFrameSafe(view yuvFrameView) (raw []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("native h264enc panic: %v", r)
		}
	}()
	desired := t.preset.VideoBitrateKbps * 1000 / 8 / t.preset.Framerate
	if desired < 1 {
		desired = 1
	}
	return t.enc.EncodeFrame(h264enc.RunParam{
		EncodeSpeed:       t.opts.EncodeSpeed,
		PreferSkip:        t.opts.PreferSkip,
		SkipSAD:           t.opts.SkipSAD,
		FrameType:         0,
		DesiredFrameBytes: desired,
		QPMin:             t.opts.QPMin,
		QPMax:             t.opts.QPMax,
		Deblock:           !t.opts.DisableDeblock,
	}, h264enc.IoYuv{
		Yuv:    [3][]byte{view.y, view.u, view.v},
		Stride: [3]int{view.strideY, view.strideC, view.strideC},
	})
}

func (t *NativeTranscoder) encodeAndSend(view yuvFrameView, outPTS, srcPTS int64, duplicated bool) error {
	if t.enc == nil {
		if err := t.initEncoder(); err != nil {
			return err
		}
	}
	raw, err := t.encodeFrameSafe(view)
	if err != nil {
		return fmt.Errorf("native h264enc: %w", err)
	}
	// h264enc's slice aliases its internal output buffer: copy immediately.
	buf := append([]byte(nil), raw...)
	nalus := splitEncodedAnnexB(buf)
	if len(nalus) == 0 {
		return fmt.Errorf("native h264enc: empty access unit")
	}
	keyframe := false
	var sps, pps []byte
	for _, n := range nalus {
		switch naluTypeH264(n) {
		case h264NALUTypeSPS:
			sps = n
		case h264NALUTypePPS:
			pps = n
		case h264NALUTypeIDR:
			keyframe = true
		}
	}
	if len(sps) > 0 || len(pps) > 0 {
		t.psMu.Lock()
		if len(sps) > 0 {
			t.paramSets.SPS = append([]byte(nil), sps...)
		}
		if len(pps) > 0 {
			t.paramSets.PPS = append([]byte(nil), pps...)
		}
		t.psMu.Unlock()
	}
	au := make(AccessUnit, len(nalus))
	copy(au, nalus)
	tau := TimedAccessUnit{
		PTS:        outPTS,
		AU:         au,
		SourcePTS:  srcPTS,
		Keyframe:   keyframe,
		Duplicated: duplicated,
	}
	select {
	case t.outQ <- tau:
		t.stats.encodedFrames.Add(1)
		var bytesOut int64
		for _, n := range nalus {
			bytesOut += int64(len(n))
		}
		t.stats.outputBytes.Add(bytesOut)
		return nil
	case <-t.ctx.Done():
		return context.Canceled
	}
}

// splitEncodedAnnexB splits an Annex-B byte stream into raw NAL units without
// stripping emulation prevention bytes. The returned slices alias data.
func splitEncodedAnnexB(data []byte) [][]byte {
	var out [][]byte
	find := func(from int) (int, int) {
		for i := from; i+2 < len(data); i++ {
			if data[i] != 0 || data[i+1] != 0 {
				continue
			}
			if data[i+2] == 1 {
				return i, 3
			}
			if i+3 < len(data) && data[i+2] == 0 && data[i+3] == 1 {
				return i, 4
			}
		}
		return -1, 0
	}
	pos, sc := find(0)
	for pos >= 0 {
		start := pos + sc
		next, nsc := find(start)
		end := len(data)
		if next >= 0 {
			end = next
		}
		if end > start {
			out = append(out, data[start:end])
		}
		if next < 0 {
			break
		}
		pos, sc = next, nsc
	}
	return out
}
