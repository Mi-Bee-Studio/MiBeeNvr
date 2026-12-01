#!/usr/bin/env python3
"""Bounded soak sampler (#1222): watch RSS/goroutines/error counters over time
and fail when a leak or instability threshold is crossed.

    python tests/soak/soak.py --metrics http://192.168.1.10:9090/metrics \
        --health http://192.168.1.10:9090/api/health \
        --duration 15m --interval 30s --out /tmp/soak.json

Standard library only; safe to run from a laptop against a live NVR.
"""

from __future__ import annotations

import argparse
import json
import sys
import time
import urllib.request

RSS_NAMES = ("nvr_process_resident_memory_bytes", "process_resident_memory_bytes")
ERR_NAMES = ("nvr_camera_connection_errors_total", "nvr_camera_errors_total")
RECONNECT = "nvr_camera_reconnect_attempts_total"


def parse_seconds(text: str) -> int:
    text = text.strip()
    if text.endswith("m"):
        return int(float(text[:-1]) * 60)
    if text.endswith("h"):
        return int(float(text[:-1]) * 3600)
    if text.endswith("s"):
        return int(float(text[:-1]))
    return int(float(text))


def parse_metrics(text: str) -> dict:
    out = {}
    for raw in text.splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        parts = line.rsplit(" ", 1)
        if len(parts) != 2:
            continue
        name = parts[0].split("{", 1)[0]
        try:
            out[name] = out.get(name, 0.0) + float(parts[1])
        except ValueError:
            continue
    return out


def sample_once(metrics_url: str, health_url: str, timeout: float = 10) -> dict:
    started = time.time()
    with urllib.request.urlopen(metrics_url, timeout=timeout) as resp:
        m = parse_metrics(resp.read().decode("utf-8", "replace"))
    rss = 0.0
    for name in RSS_NAMES:
        if m.get(name):
            rss = m[name]
            break
    health_code = 0
    health_ms = 0.0
    if health_url:
        t0 = time.time()
        try:
            with urllib.request.urlopen(health_url, timeout=timeout) as resp:
                health_code = resp.status
        except Exception:
            health_code = 0
        health_ms = (time.time() - t0) * 1000
    return {
        "t": started,
        "rss_bytes": rss,
        "goroutines": m.get("go_goroutines", 0.0),
        "errors_total": sum(m.get(n, 0.0) for n in ERR_NAMES),
        "reconnects_total": m.get(RECONNECT, 0.0),
        "health_code": health_code,
        "health_ms": health_ms,
    }


def analyze(samples: list, thresholds: dict) -> tuple[list, dict]:
    if len(samples) < 2:
        return ["fewer than two samples — cannot judge a trend"], {}
    first, last = samples[0], samples[-1]
    hours = max((last["t"] - first["t"]) / 3600.0, 1e-9)
    rss_growth = last["rss_bytes"] - first["rss_bytes"]
    goroutine_growth = last["goroutines"] - first["goroutines"]
    error_delta = max(last["errors_total"] - first["errors_total"], 0.0)
    errors_per_hour = error_delta / hours
    health_failures = sum(1 for s in samples if s["health_code"] != 200)
    summary = {
        "samples": len(samples),
        "window_minutes": round((last["t"] - first["t"]) / 60.0, 1),
        "rss_mb_first": round(first["rss_bytes"] / (1 << 20), 1),
        "rss_mb_last": round(last["rss_bytes"] / (1 << 20), 1),
        "rss_growth_mb": round(rss_growth / (1 << 20), 1),
        "rss_max_mb": round(max(s["rss_bytes"] for s in samples) / (1 << 20), 1),
        "goroutines_first": first["goroutines"],
        "goroutines_last": last["goroutines"],
        "goroutine_growth": goroutine_growth,
        "errors_total_delta": error_delta,
        "errors_per_hour": round(errors_per_hour, 1),
        "reconnects_delta": max(last["reconnects_total"] - first["reconnects_total"], 0.0),
        "health_failures": health_failures,
        "health_p95_ms": round(sorted(s["health_ms"] for s in samples)[max(0, int(len(samples) * 0.95) - 1)], 1),
    }
    failures = []
    if summary["rss_max_mb"] > thresholds["max_rss_mb"]:
        failures.append(f"RSS max {summary['rss_max_mb']:.1f} MB exceeds {thresholds['max_rss_mb']} MB")
    if rss_growth > thresholds["max_rss_growth_mb"] * (1 << 20):
        failures.append(f"RSS grew {summary['rss_growth_mb']:.1f} MB in {summary['window_minutes']:.0f} min (leak signal)")
    if goroutine_growth > thresholds["max_goroutine_growth"]:
        failures.append(f"goroutines grew by {goroutine_growth:.0f} (limit {thresholds['max_goroutine_growth']})")
    if errors_per_hour > thresholds["max_errors_per_hour"]:
        failures.append(f"error rate {errors_per_hour:.1f}/h exceeds {thresholds['max_errors_per_hour']}/h")
    if health_failures > thresholds["max_health_failures"]:
        failures.append(f"{health_failures} health checks failed")
    return failures, summary


def render(summary: dict, failures: list, thresholds: dict) -> str:
    lines = ["## Soak result", "",
             f"- window: {summary.get('window_minutes', 0)} min over {summary.get('samples', 0)} samples",
             f"- RSS: {summary.get('rss_mb_first')} → {summary.get('rss_mb_last')} MB (max {summary.get('rss_max_mb')} MB)",
             f"- goroutines: {summary.get('goroutines_first')} → {summary.get('goroutines_last')} "
             f"(growth {summary.get('goroutine_growth', 0)})",
             f"- errors: {summary.get('errors_total_delta')} ({summary.get('errors_per_hour')}/h), "
             f"reconnects {summary.get('reconnects_delta')}",
             f"- health: {summary.get('health_failures')} failures, p95 {summary.get('health_p95_ms')} ms",
             f"- thresholds: {thresholds}", ""]
    lines += [f"- FAIL {f}" for f in failures] if failures else ["- PASS: no leak or instability threshold crossed."]
    return "\n".join(lines)


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(description="Bounded NVR soak sampler")
    ap.add_argument("--metrics", required=True)
    ap.add_argument("--health", default="")
    ap.add_argument("--duration", default="15m")
    ap.add_argument("--interval", default="30s")
    ap.add_argument("--out", help="write raw samples + summary JSON here")
    ap.add_argument("--max-rss-mb", type=float, default=1024)
    ap.add_argument("--max-rss-growth-mb", type=float, default=32)
    ap.add_argument("--max-goroutine-growth", type=float, default=200)
    ap.add_argument("--max-errors-per-hour", type=float, default=120,
                    help="camera connection errors/hour; the default tolerates known chronic reconnect groups")
    ap.add_argument("--max-health-failures", type=int, default=0)
    args = ap.parse_args(argv)

    duration, interval = parse_seconds(args.duration), parse_seconds(args.interval)
    thresholds = {
        "max_rss_mb": args.max_rss_mb,
        "max_rss_growth_mb": args.max_rss_growth_mb,
        "max_goroutine_growth": args.max_goroutine_growth,
        "max_errors_per_hour": args.max_errors_per_hour,
        "max_health_failures": args.max_health_failures,
    }
    samples = []
    deadline = time.time() + duration
    try:
        while True:
            samples.append(sample_once(args.metrics, args.health))
            if time.time() >= deadline:
                break
            time.sleep(max(1, min(interval, deadline - time.time())))
    except KeyboardInterrupt:
        print("interrupted — analysing the samples collected so far")
    failures, summary = analyze(samples, thresholds)
    print(render(summary, failures, thresholds))
    if args.out:
        with open(args.out, "w", encoding="utf-8") as fh:
            json.dump({"thresholds": thresholds, "summary": summary, "failures": failures,
                       "samples": samples}, fh, indent=2)
        print(f"wrote {args.out}")
    return 1 if failures else 0


if __name__ == "__main__":
    raise SystemExit(main())
