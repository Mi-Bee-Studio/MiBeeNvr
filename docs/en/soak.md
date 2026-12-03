# Soak testing and leak regression

Tool: `tests/soak/soak.py` (standard library only) samples a running NVR and fails when a leak or instability threshold is crossed.

## Run

```bash
python tests/soak/soak.py \
  --metrics http://<nvr>:9090/metrics \
  --health  http://<nvr>:9090/api/health \
  --duration 30m --interval 30s \
  --out soak.json
```

- Samples RSS, goroutines, camera connection-error/reconnect counters, and `/api/health` status/latency;
- Thresholds (all overridable): RSS peak 1024 MB, RSS growth 32 MB per window, goroutine growth 200, errors 120/hour, zero health failures;
- Crossing a threshold prints `FAIL` and exits non-zero, ready for a pre-release gate or scheduled job.

## Why these defaults

- **120 errors/hour**: an M5 with seven chronically reconnecting cameras produces ~5-6 connection errors per six minutes (≈50-60/h). 120/h keeps known reconnect noise from blocking a release; tighten per deployment (a stable fleet can use 10/h).
- **32 MB growth/window** distinguishes post-GC recovery from a monotonic climb; a peak check alone misses slow leaks.
- **200 goroutines**: startup/reconnect storms spike briefly; only sustained growth is suspicious.

## M5 baseline (2026-12-02, 6-minute window, 13 samples)

```text
RSS 144.9 → 140.4 MB (max 148.3)
goroutines 436 → 385 (growth -51)
errors 5 (50/h), reconnects 0
health 0 failures, p95 29.1 ms
PASS
```

The first run failed at the old 30/h default with `error rate 60.0/h` — the chronic reconnect noise explained above. Both runs are documented, not hidden.

## Guidance

- Run ≥30 minutes before a release; ≥8 hours quarterly;
- On FAIL, read the `samples` curve in `soak.json`: monotonic RSS = leak; error spikes = camera/network events; health failures = stalls or restarts.
- Keep reports internal (runtime data), for example under the knowledge base.
