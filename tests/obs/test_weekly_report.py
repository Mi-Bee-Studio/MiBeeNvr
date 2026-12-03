import datetime as dt
import unittest

from weekly_report import Metrics, Sample, histogram_p95, parse_metrics, render

FIXTURE = """
# HELP process_resident_memory_bytes RSS
process_resident_memory_bytes 5.5e+08
go_goroutines 143
process_start_time_seconds 1700000000
nvr_camera_reconnect_attempts_total{camera="cam-bad"} 42
nvr_camera_reconnect_attempts_total{camera="cam-ok"} 1
nvr_camera_connection_errors_total{camera="cam-bad"} 3
nvr_segment_write_duration_seconds_bucket{le="0.5"} 50
nvr_segment_write_duration_seconds_bucket{le="1"} 90
nvr_segment_write_duration_seconds_bucket{le="2"} 99
nvr_segment_write_duration_seconds_bucket{le="+Inf"} 100
nvr_recording_bytes_total 1.073741824e+10
nvr_segments_created_total 1234
nvr_cleanup_deleted_total 56
nvr_streamhub_frames_in_total 987654
"""


class WeeklyReportTest(unittest.TestCase):
    def test_parses_labels_and_values(self):
        m = parse_metrics('nvr_x{camera="a"} 2\nnvr_y 3.5\n')
        self.assertEqual(3.5, m.scalar("nvr_y"))
        self.assertEqual("a", m.get("nvr_x")[0].labels["camera"])

    def test_histogram_p95_is_upper_bound_of_crossing_bucket(self):
        got = histogram_p95(parse_metrics(FIXTURE), "nvr_segment_write_duration_seconds")
        self.assertIsNotNone(got)
        self.assertEqual((2.0, 100.0), got)

    def test_report_orders_cameras_and_flags_thresholds(self):
        now = dt.datetime(2026, 12, 2, tzinfo=dt.timezone.utc)
        report = render(parse_metrics(FIXTURE), generated_at=now, source="fixture")
        self.assertIn("# MiBee NVR weekly observability report — 2026-12-02", report)
        self.assertIn("| cam-bad | 45 |", report)
        self.assertIn("| segment write | 2000 ms | 100 |", report)
        self.assertIn("RSS: **525 MiB**", report)
        self.assertIn("Camera `cam-bad` had 45 reconnects", report)
        section = report.split("## Cameras")[1].split("## Latency")[0]
        self.assertLess(section.index("cam-bad"), section.index("cam-ok"))

    def test_segment_p95_threshold_triggers(self):
        report = render(parse_metrics(FIXTURE), generated_at=dt.datetime(2026, 12, 2, tzinfo=dt.timezone.utc),
                        thresholds={"segment_write_p95_ms": 500})
        self.assertIn("segment write p95 2000 ms exceeds 500 ms", report)

    def test_prefixed_process_metrics_and_unknown_values(self):
        report = render(parse_metrics("nvr_process_resident_memory_bytes 1.5e+08\ngo_goroutines 12\n"),
                        generated_at=dt.datetime(2026, 12, 2, tzinfo=dt.timezone.utc))
        self.assertIn("RSS: **143 MiB**", report)
        self.assertNotIn("uptime", report)

    def test_empty_input_degrades_gracefully(self):
        report = render(Metrics(), generated_at=dt.datetime(2026, 12, 2, tzinfo=dt.timezone.utc))
        self.assertIn("No metrics were scraped", report)

    def test_no_findings_message(self):
        clean = """
process_resident_memory_bytes 1e8
go_goroutines 20
nvr_camera_reconnect_attempts_total{camera="cam-ok"} 1
"""
        report = render(parse_metrics(clean), generated_at=dt.datetime(2026, 12, 2, tzinfo=dt.timezone.utc))
        self.assertIn("Nothing crossed the default thresholds", report)


if __name__ == "__main__":
    unittest.main()
