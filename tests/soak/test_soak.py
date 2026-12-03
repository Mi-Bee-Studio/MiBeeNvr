import unittest

from soak import analyze, parse_metrics, parse_seconds, render

TH = {"max_rss_mb": 1024, "max_rss_growth_mb": 32, "max_goroutine_growth": 200,
      "max_errors_per_hour": 120, "max_health_failures": 0}


def series(rss, gor, err, code=200, step=60.0):
    return [{"t": i * step, "rss_bytes": r * (1 << 20), "goroutines": g, "errors_total": e,
             "reconnects_total": 0, "health_code": code, "health_ms": 5.0}
            for i, (r, g, e) in enumerate(zip(rss, gor, err))]


class SoakTest(unittest.TestCase):
    def test_parses_durations_and_metrics(self):
        self.assertEqual(900, parse_seconds("15m"))
        self.assertEqual(30, parse_seconds("30s"))
        self.assertEqual(3600, parse_seconds("1h"))
        m = parse_metrics('nvr_x{a="1"} 2\nnvr_y 3.5\n')
        self.assertEqual(2.0, m["nvr_x"])
        self.assertEqual(3.5, m["nvr_y"])

    def test_stable_run_passes(self):
        failures, summary = analyze(series([140, 141, 142], [200, 201, 202], [5, 5, 5]), TH)
        self.assertEqual([], failures)
        self.assertEqual(2.0, summary["rss_growth_mb"])
        self.assertEqual(0, summary["errors_total_delta"])

    def test_leak_and_error_rate_fail(self):
        failures, _ = analyze(series([140, 200, 260], [200, 300, 450], [0, 100, 300]), TH)
        joined = " ".join(failures)
        self.assertIn("RSS grew", joined)
        self.assertIn("goroutines grew", joined)
        self.assertIn("error rate", joined)

    def test_health_failures_fail(self):
        failures, _ = analyze(series([140, 140], [200, 200], [0, 0], code=503), TH)
        self.assertIn("health checks failed", " ".join(failures))

    def test_render_reports_pass_or_fail(self):
        ok = analyze(series([140, 140], [200, 200], [0, 0]), TH)
        self.assertIn("PASS", render(ok[1], ok[0], TH))
        bad = analyze(series([140, 260], [200, 500], [0, 0]), TH)
        self.assertIn("FAIL", render(bad[1], bad[0], TH))

    def test_too_few_samples(self):
        failures, _ = analyze(series([140], [200], [0]), TH)
        self.assertTrue(failures)

    def test_rss_absolute_limit(self):
        th = dict(TH, max_rss_mb=100)
        failures, _ = analyze(series([140, 140], [200, 200], [0, 0]), th)
        self.assertIn("exceeds 100", " ".join(failures))


if __name__ == "__main__":
    unittest.main()
