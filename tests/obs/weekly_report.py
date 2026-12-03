#!/usr/bin/env python3
"""Weekly observability report generator (#1233).

Reads a Prometheus text exposition (the NVR's /metrics) and renders a Markdown
report: process health, the cameras that reconnect/error the most, p95 latency
from histograms, storage/recording throughput, and rule-based findings that a
maintainer can turn into issues. No third-party dependencies.

Usage:
    python tools/obs/weekly_report.py --metrics http://127.0.0.1:9090/metrics
    python tools/obs/weekly_report.py --file metrics.txt --out report.md
"""

from __future__ import annotations

import argparse
import datetime as _dt
import json
import re
import sys
import urllib.request
from dataclasses import dataclass, field

LINE_RE = re.compile(r'^([a-zA-Z_:][a-zA-Z0-9_:]*)(\{[^}]*\})?\s+([-+0-9.eENaninf]+)$')
LABEL_RE = re.compile(r'([a-zA-Z_][a-zA-Z0-9_]*)="((?:[^"\\]|\\.)*)"')

DEFAULT_THRESHOLDS = {
    "reconnects": 10,
    "segment_write_p95_ms": 2000,
    "merge_p95_ms": 60000,
    "sqlite_p95_ms": 100,
    "rss_bytes": 1 << 30,
}


@dataclass
class Sample:
    name: str
    labels: dict
    value: float


@dataclass
class Metrics:
    samples: list = field(default_factory=list)

    def get(self, name: str) -> list:
        return [s for s in self.samples if s.name == name]

    def scalar(self, name: str, default: float = 0.0) -> float:
        rows = self.get(name)
        return rows[0].value if rows else default


def parse_metrics(text: str) -> Metrics:
    out = Metrics()
    for raw in text.splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        m = LINE_RE.match(line)
        if not m:
            continue
        labels = {k: v for k, v in LABEL_RE.findall(m.group(2) or "")}
        try:
            value = float(m.group(3))
        except ValueError:
            continue
        out.samples.append(Sample(m.group(1), labels, value))
    return out


def histogram_p95(metrics: Metrics, base: str) -> tuple[float, float] | None:
    """Returns (p95 seconds, sample count) for one histogram family."""
    buckets = [s for s in metrics.get(base + "_bucket")]
    if not buckets:
        return None
    total = max(s.value for s in buckets if s.labels.get("le") == "+Inf") if any(
        s.labels.get("le") == "+Inf" for s in buckets) else max(s.value for s in buckets)
    if total <= 0:
        return None
    target = total * 0.95
    ordered = []
    for s in buckets:
        le = s.labels.get("le")
        if le in (None, "+Inf"):
            continue
        try:
            ordered.append((float(le), s.value))
        except ValueError:
            continue
    ordered.sort()
    for le, cumulative in ordered:
        if cumulative >= target:
            return le, total
    return (ordered[-1][0] if ordered else 0.0), total


def top_by_label(metrics: Metrics, names: list[str], label: str, limit: int = 5):
    totals: dict[str, float] = {}
    for name in names:
        for s in metrics.get(name):
            key = s.labels.get(label) or s.labels.get("camera") or s.labels.get("camera_id") or "unknown"
            totals[key] = totals.get(key, 0.0) + s.value
    return sorted(totals.items(), key=lambda kv: kv[1], reverse=True)[:limit]


def render(metrics: Metrics, generated_at: _dt.datetime | None = None,
           thresholds: dict | None = None, source: str = "") -> str:
    th = dict(DEFAULT_THRESHOLDS)
    if thresholds:
        th.update(thresholds)
    now = generated_at or _dt.datetime.now(_dt.timezone.utc)
    lines = [f"# MiBee NVR weekly observability report — {now:%Y-%m-%d}", ""]
    if source:
        lines += [f"Source: `{source}`", ""]
    if not metrics.samples:
        lines += ["No metrics were scraped — check that the NVR is running and /metrics is reachable.", ""]
        return "\n".join(lines)

    # The NVR exports its own process gauges (nvr_process_*) alongside any
    # runtime-level ones; accept both and render "unknown" instead of a
    # misleading zero.
    rss = metrics.scalar("process_resident_memory_bytes") or metrics.scalar("nvr_process_resident_memory_bytes")
    goroutines = metrics.scalar("go_goroutines")
    start = metrics.scalar("process_start_time_seconds") or metrics.scalar("nvr_process_start_time_seconds")
    lines += ["## Process", ""]
    lines.append(f"- RSS: **{rss / (1 << 20):.0f} MiB**" if rss > 0 else "- RSS: unknown (not exported)")
    lines.append(f"- goroutines: **{goroutines:.0f}**" if goroutines > 0 else "- goroutines: unknown")
    if start:
        lines.append(f"- uptime: **{(now.timestamp() - start) / 3600:.1f} h**")
    lines.append("")

    lines += ["## Cameras needing attention", ""]
    top = top_by_label(metrics, ["nvr_camera_reconnect_attempts_total",
                                 "nvr_camera_connection_errors_total",
                                 "nvr_camera_errors_total"], "camera")
    if top:
        lines += ["| camera | reconnects + errors |", "|---|---|"]
        for cam, val in top:
            lines.append(f"| {cam} | {val:.0f} |")
    else:
        lines.append("No per-camera reconnect/error counters were exported.")
    lines.append("")

    lines += ["## Latency p95", "", "| path | p95 | samples |", "|---|---|---|"]
    latencies = []
    for base, label in [
        ("nvr_segment_write_duration_seconds", "segment write"),
        ("nvr_merge_duration_seconds", "merge"),
        ("nvr_rolling_merge_latency_seconds", "rolling merge"),
        ("nvr_sqlite_query_duration_seconds", "sqlite query"),
        ("nvr_cleanup_duration_seconds", "cleanup"),
        ("nvr_codec_probe_duration_seconds", "codec probe"),
    ]:
        got = histogram_p95(metrics, base)
        if got:
            p95, count = got
            latencies.append((label, p95, count))
            lines.append(f"| {label} | {p95 * 1000:.0f} ms | {count:.0f} |")
    if not latencies:
        lines.append("| — | no histograms | — |")
    lines.append("")

    lines += ["## Throughput", "",
              f"- recording bytes: **{metrics.scalar('nvr_recording_bytes_total') / (1 << 30):.1f} GiB**",
              f"- segments created: **{metrics.scalar('nvr_segments_created_total'):.0f}**",
              f"- cleanup deleted: **{metrics.scalar('nvr_cleanup_deleted_total'):.0f}**",
              f"- streamhub frames in: **{metrics.scalar('nvr_streamhub_frames_in_total'):.0f}**", ""]

    findings = []
    if rss > 0 and rss > th["rss_bytes"]:
        findings.append(f"RSS {rss / (1 << 20):.0f} MiB exceeds the {th['rss_bytes'] / (1 << 30):.1f} GiB budget — check for leaks with pprof.")
    for cam, val in top:
        if val >= th["reconnects"]:
            findings.append(f"Camera `{cam}` had {val:.0f} reconnects/errors (threshold {th['reconnects']}) — check power/network or credentials.")
    for label, p95, _ in latencies:
        key = {"segment write": "segment_write_p95_ms", "merge": "merge_p95_ms",
               "sqlite query": "sqlite_p95_ms"}.get(label)
        if key and p95 * 1000 > th[key]:
            findings.append(f"{label} p95 {p95 * 1000:.0f} ms exceeds {th[key]} ms.")
    lines += ["## Findings", ""]
    lines += [f"- {f}" for f in findings] if findings else ["- Nothing crossed the default thresholds this week."]
    lines += ["", "> The report does not file issues automatically. A maintainer reviews it and opens",
              "> one issue per finding, quoting the relevant row so the metric is traceable.", ""]
    return "\n".join(lines)


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(description="Render the weekly NVR observability report")
    src = ap.add_mutually_exclusive_group(required=True)
    src.add_argument("--metrics", help="URL of the Prometheus endpoint")
    src.add_argument("--file", help="path to a scraped metrics text file")
    ap.add_argument("--out", help="write Markdown here (default: stdout)")
    ap.add_argument("--thresholds", help="JSON file overriding DEFAULT_THRESHOLDS")
    args = ap.parse_args(argv)

    if args.metrics:
        with urllib.request.urlopen(args.metrics, timeout=15) as resp:
            text = resp.read().decode("utf-8", "replace")
        source = args.metrics
    else:
        with open(args.file, encoding="utf-8") as fh:
            text = fh.read()
        source = args.file
    thresholds = None
    if args.thresholds:
        with open(args.thresholds, encoding="utf-8") as fh:
            thresholds = json.load(fh)
    report = render(parse_metrics(text), thresholds=thresholds, source=source)
    if args.out:
        with open(args.out, "w", encoding="utf-8") as fh:
            fh.write(report)
        print(f"wrote {args.out} ({len(report)} bytes)")
    else:
        sys.stdout.write(report)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
