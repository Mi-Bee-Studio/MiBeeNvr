# Weekly observability report and optimization loop

The goal: let data answer "what regressed this week?" instead of guesswork. The tool is `tests/obs/weekly_report.py` (standard library only, no dependencies).

## Generate the report

```bash
# straight from a running NVR
python tests/obs/weekly_report.py --metrics http://192.168.1.10:9090/metrics --out weekly.md

# or scrape first and render offline (archival/redaction friendly)
curl -s http://192.168.1.10:9090/metrics > metrics.txt
python tests/obs/weekly_report.py --file metrics.txt --out weekly.md
```

Sections:

- **Process**: RSS, goroutines, uptime;
- **Cameras needing attention**: top 5 from `nvr_camera_reconnect_attempts_total` + `nvr_camera_connection_errors_total` + `nvr_camera_errors_total`;
- **Latency p95**: segment write / merge / rolling merge / sqlite query / cleanup / codec probe (histogram bucket estimate);
- **Throughput**: recording bytes, segments, cleanup deletions, streamhub frames;
- **Findings**: rows that crossed the default thresholds (ready to quote in an issue).

Default thresholds (override with `--thresholds thresholds.json`):

| Metric | Threshold |
|---|---|
| reconnects+errors per camera | 10 |
| segment write p95 | 2000 ms |
| merge p95 | 60000 ms |
| sqlite query p95 | 100 ms |
| process RSS | 1 GiB |

## The loop (reports do not file issues)

1. Generate weekly, keep at least four weeks under `<data>/reports/weekly-YYYY-WW.md` (or the internal knowledge base);
2. A maintainer reviews **Findings** and the top-5 table;
3. Open one issue per confirmed regression, **quoting the report row** (camera IDs may be replaced with indexes) plus "metric → impact → expectation";
4. After the fix, regenerate and compare thresholds/top-5 to confirm recovery.

> The report contains camera IDs and runtime data: keep it internal. Redact before sharing publicly.

## Tests

```bash
cd tests/obs && python -m unittest -v test_weekly_report
```

Covers label parsing, histogram p95, top-5 ordering, threshold triggers, empty input and the no-findings message.


## System health panel and front-end RUM (v0.15+)

- The dashboard's "System health" card shows tier, RSS/goroutines, disk free, camera state distribution and playback sample counts (WebRTC first-frame average in ms) from `GET /api/system/health-panel` (read-only, cheap queries).
- Front-end RUM is on by default with 10% sampling and reports event kind/protocol/duration only (first frame, stall, protocol fallback, decode degrade, long task) — **never** camera names, IPs or frames. It can be disabled in the same card (persisted in localStorage).
- Events go to `POST /api/rum` (batches of ≤50) and surface in the health card; a best-effort flush runs on page hide.
