/**
 * Minimal MP4 demuxer for the playback-page H.265/H.264 decode fallback
 * (#1399 follow-up — "回放兼容线").
 *
 * The live paths stream a custom WS protocol that already carries raw NAL
 * units; recorded files are progressive MP4, which the browsers without
 * MSE-HEVC refuse to play. This module extracts what
 * `lib/webcodecs-player/Decoder` needs from a (fully fetched) MP4:
 *   - the video codec (avc1/avc3 → h264, hev1/hvc1 → h265)
 *   - the decoder configuration NALs (avcC → SPS/PPS, hvcC → VPS/SPS/PPS)
 *     mapped onto the shared `CodecInfo` shape
 *   - every video sample as length-prefixed-box NAL units (length field
 *     stripped, ready for `Decoder.decode(nalus, ptsMs, isKeyframe)`)
 *   - the sample timing (stts deltas → ms) and keyframe marks (stss)
 *
 * Scope: single video track (the NVR muxer writes exactly one). Audio is NOT
 * demuxed — browsers play an MP4's audio track natively through a plain
 * <audio> element, which doubles as the playback clock in the file player.
 */

export interface Mp4Sample {
  /** NAL units without their length prefixes (and without start codes). */
  nalus: Uint8Array[];
  /** Presentation timestamp in milliseconds. */
  ptsMs: number;
  isKeyframe: boolean;
}

export interface DemuxedVideo {
  codec: 'h264' | 'h265';
  codecInfo: {
    codec: 'h264' | 'h265';
    profile: number;
    level: number;
    sps: Uint8Array;
    pps: Uint8Array;
    vps?: Uint8Array;
  };
  timescale: number;
  durationMs: number;
  samples: Mp4Sample[];
  hasAudioTrack: boolean;
}

class Reader {
  view: DataView;
  constructor(public buf: ArrayBuffer) {
    this.view = new DataView(buf);
  }
  u8(off: number) {
    return this.view.getUint8(off);
  }
  u16(off: number) {
    return this.view.getUint16(off);
  }
  u32(off: number) {
    return this.view.getUint32(off);
  }
  u64(off: number) {
    return Number(this.view.getBigUint64(off));
  }
  bytes(off: number, len: number) {
    return new Uint8Array(this.buf, off, len);
  }
  str(off: number, len: number) {
    return String.fromCharCode(...new Uint8Array(this.buf, off, len));
  }
}

/** Walks the top-level box list; returns absolute [start, end) of each box. */
function topLevelBoxes(r: Reader): Array<{ type: string; start: number; end: number }> {
  const out: Array<{ type: string; start: number; end: number }> = [];
  let off = 0;
  while (off + 8 <= r.buf.byteLength) {
    let size = r.u32(off);
    const type = r.str(off + 4, 4);
    let headerLen = 8;
    if (size === 1) {
      // 64-bit largesize
      size = Number(r.view.getBigUint64(off + 8));
      headerLen = 16;
    } else if (size === 0) {
      size = r.buf.byteLength - off; // extends to EOF
    }
    if (size < headerLen) break;
    out.push({ type, start: off, end: off + size });
    off += size;
  }
  return out;
}

/** Iterates child boxes of a container box (skipping its 8-byte header). */
function childBoxes(r: Reader, start: number, end: number) {
  const out: Array<{ type: string; start: number; end: number }> = [];
  let off = start + 8;
  while (off + 8 <= end) {
    let size = r.u32(off);
    const type = r.str(off + 4, 4);
    let headerLen = 8;
    if (size === 1) {
      size = Number(r.view.getBigUint64(off + 8));
      headerLen = 16;
    }
    if (size < headerLen || off + size > end) break;
    out.push({ type, start: off, end: off + size });
    off += size;
  }
  return out;
}

function findBox(r: Reader, start: number, end: number, path: string[]): { start: number; end: number } | null {
  let cur = { start, end };
  for (const type of path) {
    const kids = childBoxes(r, cur.start, cur.end);
    const hit = kids.find((k) => k.type === type);
    if (!hit) return null;
    cur = hit;
  }
  return cur;
}

interface VideoTrack {
  codec: 'h264' | 'h265';
  profile: number;
  level: number;
  configNals: { sps: Uint8Array[]; pps: Uint8Array[]; vps: Uint8Array[] };
  lengthSize: number;
  timescale: number;
  chunkOffsets: number[];
  sampleSizes: number[];
  sampleToChunk: Array<{ firstChunk: number; samplesPerChunk: number }>;
  deltas: number[]; // stts per-sample deltas (timescale units)
  compositionOffsets: number[]; // ctts per-sample offsets (empty = no B-frames)
  keyframeSampleNumbers: Set<number> | null; // stss; null = every sample is a keyframe
  sampleDescriptionIndex: number;
}

/** Parses avcC / hvcC into per-type NAL arrays (payloads without start codes). */
function parseCodecConfig(r: Reader, boxStart: number, boxEnd: number, codec: 'h264' | 'h265') {
  // avcC/hvcC are child boxes of the VisualSampleEntry, whose fixed header is
  // 78 bytes (8 box header + 6 reserved + 2 data-ref + 16 predefined + 16
  // width/height/resolution + 4 reserved + 2 frame-count + 32 compressor +
  // 2 depth + 2 pre-defined).
  const SAMPLE_ENTRY_FIXED = 78;
  const kids = childBoxes(r, boxStart + SAMPLE_ENTRY_FIXED, boxEnd);
  const cfg = kids.find((k) => (codec === 'h264' ? k.type === 'avcC' : k.type === 'hvcC'));
  if (!cfg) throw new Error(`mp4-demux: missing ${codec === 'h264' ? 'avcC' : 'hvcC'} record`);

  const nals = { sps: [] as Uint8Array[], pps: [] as Uint8Array[], vps: [] as Uint8Array[] };
  const body = cfg.start + 8;
  if (codec === 'h264') {
    // avcC: configurationVersion(1) profile(1) compat(1) level(1) 1111xx(2)
    // numOfSPS(5)|lengthSizeMinusOne(3) — we need profile/level + SPS/PPS.
    const profile = r.u8(body + 1);
    const level = r.u8(body + 3);
    const spsCount = r.u8(body + 5) & 0x1f;
    let off = body + 6;
    for (let i = 0; i < spsCount; i++) {
      const len = r.u16(off);
      nals.sps.push(r.bytes(off + 2, len));
      off += 2 + len;
    }
    const ppsCount = r.u8(off);
    off += 1;
    for (let i = 0; i < ppsCount; i++) {
      const len = r.u16(off);
      nals.pps.push(r.bytes(off + 2, len));
      off += 2 + len;
    }
    return { profile, level, nals, lengthSize: (r.u8(body + 4) & 0x03) + 1 };
  }

  // hvcC: config(22ish bytes, positions: profile_space/tier/... at body+1,
  // level at body+13), numOfArrays at body+22.
  const profile = r.u8(body + 1) & 0x1f; // general_profile_idc (5 bits)
  const level = r.u8(body + 13) & 0x3f; // general_level_idc (6-bit value)
  const numOfArrays = r.u8(body + 22);
  let off = body + 23;
  for (let i = 0; i < numOfArrays; i++) {
    const nalType = r.u8(off) & 0x3f;
    const count = r.u16(off + 1);
    off += 3;
    for (let j = 0; j < count; j++) {
      const len = r.u16(off);
      const nal = r.bytes(off + 2, len);
      off += 2 + len;
      // HEVC parameter-set NAL types: VPS=32, SPS=33, PPS=34
      if (nalType === 32) nals.vps.push(nal);
      else if (nalType === 33) nals.sps.push(nal);
      else if (nalType === 34) nals.pps.push(nal);
    }
  }
  return { profile, level, nals, lengthSize: (r.u8(body + 21) & 0x03) + 1 };
}

/** Splits one MP4 sample (length-prefixed NAL boxes) into NAL payloads. */
function sampleNalus(r: Reader, off: number, size: number, lengthSize: number): Uint8Array[] {
  const nalus: Uint8Array[] = [];
  let p = off;
  const end = off + size;
  while (p + lengthSize <= end) {
    let len = 0;
    for (let i = 0; i < lengthSize; i++) len = len * 256 + r.u8(p + i);
    p += lengthSize;
    if (len <= 0 || p + len > end) break;
    nalus.push(r.bytes(p, len));
    p += len;
  }
  return nalus;
}

/**
 * Demuxes a fully-fetched MP4 into the video track's codec config and samples.
 * Throws on non-MP4 input, a missing video track, or unsupported codecs
 * (anything other than H.264/H.265 — e.g. MJPEG segments, which the NVR
 * stores as single-image MP4s and which never needed this fallback).
 */
export function demuxMp4Video(buf: ArrayBuffer): DemuxedVideo {
  const r = new Reader(buf);
  const top = topLevelBoxes(r);
  const moov = top.find((b) => b.type === 'moov');
  if (!moov) throw new Error('mp4-demux: no moov box (not an MP4, or fragmented MP4 without moov)');

  // Locate the video trak (hdlr type 'vide').
  let video: VideoTrack | null = null;
  let hasAudioTrack = false;
  for (const trak of childBoxes(r, moov.start, moov.end)) {
    if (trak.type !== 'trak') continue;
    const hdlr = findBox(r, trak.start, trak.end, ['mdia', 'hdlr']);
    if (!hdlr || r.str(hdlr.start + 16, 4) !== 'vide') continue;

    const mdia = findBox(r, trak.start, trak.end, ['mdia'])!;
    const minf = findBox(r, mdia.start, mdia.end, ['minf'])!;
    const stbl = findBox(r, minf.start, minf.end, ['stbl'])!;
    const stsd = childBoxes(r, stbl.start, stbl.end).find((k) => k.type === 'stsd');
    if (!stsd) continue;

    // stsd: 4 version/flags + 1 entry_count, then the sample entry.
    const entryCount = r.u32(stsd.start + 12);
    if (entryCount < 1) continue;
    const entryStart = stsd.start + 16;
    const entryType = r.str(entryStart + 4, 4);
    let codec: 'h264' | 'h265';
    if (entryType === 'avc1' || entryType === 'avc3') codec = 'h264';
    else if (entryType === 'hev1' || entryType === 'hvc1') codec = 'h265';
    else continue; // unsupported video codec for this track

    const cfg = parseCodecConfig(r, entryStart, stsd.end, codec);

    // mdhd: version(1)+flags(3)+ctime(4|8)+mtime(4|8)+timescale(4)+duration(4|8)
    const mdhd = findBox(r, mdia.start, mdia.end, ['mdhd'])!;
    const version = r.u8(mdhd.start + 8);
    const timescale = version === 0 ? r.u32(mdhd.start + 20) : r.u32(mdhd.start + 28);

    const stts = findBox(r, stbl.start, stbl.end, ['stts'])!;
    const stsc = findBox(r, stbl.start, stbl.end, ['stsc'])!;
    const stsz = findBox(r, stbl.start, stbl.end, ['stsz'])!;
    const stco = findBox(r, stbl.start, stbl.end, ['stco']) ?? findBox(r, stbl.start, stbl.end, ['co64']);
    if (!stts || !stsc || !stsz || !stco) throw new Error('mp4-demux: missing mandatory stbl tables');

    // stts deltas
    const deltas: number[] = [];
    const sttsCount = r.u32(stts.start + 12);
    let off = stts.start + 16;
    for (let i = 0; i < sttsCount; i++) {
      const run = r.u32(off);
      const delta = r.u32(off + 4);
      off += 8;
      for (let j = 0; j < run; j++) deltas.push(delta);
    }

    // stsz: all-same-size flag or per-sample table
    const sizes: number[] = [];
    const sampleCount = r.u32(stsz.start + 16);
    const uniform = r.u32(stsz.start + 12);
    if (uniform !== 0) {
      for (let i = 0; i < sampleCount; i++) sizes.push(uniform);
    } else {
      for (let i = 0; i < sampleCount; i++) sizes.push(r.u32(stsz.start + 20 + i * 4));
    }

    // stsc runs → per-chunk sample counts
    const perChunk: number[] = [];
    const stscCount = r.u32(stsc.start + 12);
    let soff = stsc.start + 16;
    const runs: Array<{ first: number; count: number }> = [];
    for (let i = 0; i < stscCount; i++) {
      runs.push({ first: r.u32(soff), count: r.u32(soff + 4) });
      soff += 12;
    }
    const totalChunks = (() => {
      // chunk count = entries in stco
      return r.u32(stco.start + 12);
    })();
    for (let c = 1; c <= totalChunks; c++) {
      let count = 0;
      for (let i = runs.length - 1; i >= 0; i--) {
        if (runs[i].first <= c) {
          count = runs[i].count;
          break;
        }
      }
      perChunk.push(count);
    }

    // stco offsets (32-bit only — NVR muxer never writes co64)
    const isCo64 = childBoxes(r, stbl.start, stbl.end).some((k) => k.type === 'co64' && k.start === stco.start);
    const chunkOffsets: number[] = [];
    const coCount = r.u32(stco.start + 12);
    let coff = stco.start + 16;
    for (let i = 0; i < coCount; i++) {
      chunkOffsets.push(isCo64 ? r.u64(coff) : r.u32(coff));
      coff += isCo64 ? 8 : 4;
    }

    // ctts (composition offsets): stts accumulates DECODE-order timestamps;
    // with B-frames presentation order differs, so each sample's PTS is
    // dts + ctts offset (version 0: unsigned in practice — offsets can be
    // negative in theory, treated as signed int32 here for safety).
    const ctts = childBoxes(r, stbl.start, stbl.end).find((k) => k.type === 'ctts');
    const compositionOffsets: number[] = [];
    if (ctts) {
      const cCount = r.u32(ctts.start + 12);
      let coff = ctts.start + 16;
      const version = r.u8(ctts.start + 8);
      for (let i = 0; i < cCount; i++) {
        const run = r.u32(coff);
        const raw = r.u32(coff + 4);
        compositionOffsets.push(run, version === 0 ? raw | 0 : raw);
        coff += 8;
      }
      // Expand the run-length pairs per sample
      const expanded: number[] = [];
      for (let i = 0; i < compositionOffsets.length; i += 2) {
        for (let j = 0; j < compositionOffsets[i]; j++) expanded.push(compositionOffsets[i + 1]);
      }
      compositionOffsets.length = 0;
      compositionOffsets.push(...expanded);
    }

    // stss keyframe sample numbers (1-based); absent → all keyframes
    const stss = childBoxes(r, stbl.start, stbl.end).find((k) => k.type === 'stss');
    const keyframes = new Set<number>();
    if (stss) {
      const kfCount = r.u32(stss.start + 12);
      for (let i = 0; i < kfCount; i++) keyframes.add(r.u32(stss.start + 16 + i * 4));
    }

    video = {
      codec,
      profile: cfg.profile,
      level: cfg.level,
      configNals: cfg.nals,
      lengthSize: cfg.lengthSize,
      timescale,
      chunkOffsets,
      sampleSizes: sizes,
      sampleToChunk: perChunk.map((count, idx) => ({ firstChunk: idx + 1, samplesPerChunk: count })),
      deltas,
      compositionOffsets,
      keyframeSampleNumbers: stss ? keyframes : null,
      sampleDescriptionIndex: 1,
    };
    void video.sampleDescriptionIndex;
  }

  if (!video) throw new Error('mp4-demux: no H.264/H.265 video track found');

  // Detect an audio track for the player (the <audio> clock needs to know).
  for (const trak of childBoxes(r, moov.start, moov.end)) {
    if (trak.type !== 'trak') continue;
    const hdlr = findBox(r, trak.start, trak.end, ['mdia', 'hdlr']);
    if (hdlr && r.str(hdlr.start + 16, 4) === 'soun') {
      hasAudioTrack = true;
      break;
    }
  }

  // Walk chunk → samples: chunk c holds perChunk[c] samples at
  // chunkOffsets[c]; samples inside a chunk are contiguous; timing is the
  // flat stts delta stream.
  const clean: Mp4Sample[] = [];
  let flat = 0;
  let dtsUnits = 0;
  let maxPtsUnits = 0;
  for (let c = 0; c < video.chunkOffsets.length; c++) {
    const count = video.sampleToChunk[c]?.samplesPerChunk ?? 0;
    let off = video.chunkOffsets[c];
    for (let s = 0; s < count; s++) {
      const size = video.sampleSizes[flat] ?? 0;
      const sampleNumber = flat + 1; // 1-based for stss
      const isKey = video.keyframeSampleNumbers
        ? video.keyframeSampleNumbers.has(sampleNumber)
        : true;
      const comp = video.compositionOffsets[flat] ?? 0;
      const ptsUnits = dtsUnits + comp;
      if (ptsUnits > maxPtsUnits) maxPtsUnits = ptsUnits;
      clean.push({
        nalus: sampleNalus(r, off, size, video.lengthSize),
        ptsMs: video.timescale > 0 ? (ptsUnits / video.timescale) * 1000 : 0,
        isKeyframe: isKey,
      });
      dtsUnits += video.deltas[flat] ?? 0;
      off += size;
      flat++;
    }
  }

  const durationMs = video.timescale > 0 ? (maxPtsUnits / video.timescale) * 1000 : 0;

  return {
    codec: video.codec,
    codecInfo: {
      codec: video.codec,
      profile: video.profile,
      level: video.level,
      sps: video.configNals.sps[0] ?? new Uint8Array(),
      pps: video.configNals.pps[0] ?? new Uint8Array(),
      vps: video.codec === 'h265' ? video.configNals.vps[0] : undefined,
    },
    timescale: video.timescale,
    durationMs,
    samples: clean,
    hasAudioTrack,
  };
}
