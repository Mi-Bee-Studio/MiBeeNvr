import unittest

from baseline import compare, parse_bench

FIXTURE = """
BenchmarkMerge32MB-8  100  1234567 ns/op  512.5 MB/s  1024 B/op  7 allocs/op
BenchmarkSegmentWrite-8  200  2500 ns/op  80.0 MB/s  64 B/op  1 allocs/op
"""


class BaselineTest(unittest.TestCase):
    def test_parse(self):
        got = parse_bench(FIXTURE)
        self.assertEqual(1234567.0, got["BenchmarkMerge32MB-8"]["ns_per_op"])
        self.assertEqual(512.5, got["BenchmarkMerge32MB-8"]["mb_per_s"])
        self.assertEqual(7.0, got["BenchmarkMerge32MB-8"]["allocs_per_op"])

    def test_compare_passes_within_budget(self):
        base = parse_bench(FIXTURE)
        current = parse_bench(FIXTURE)
        failures, warnings = compare(base, current, 15)
        self.assertEqual([], failures)
        self.assertEqual([], warnings)

    def test_compare_flags_latency_regression(self):
        base = parse_bench(FIXTURE)
        current = parse_bench(FIXTURE.replace("1234567 ns/op", "2000000 ns/op"))
        failures, _ = compare(base, current, 15)
        self.assertTrue(any("ns/op" in f for f in failures))

    def test_compare_flags_throughput_drop(self):
        base = parse_bench(FIXTURE)
        current = parse_bench(FIXTURE.replace("512.5 MB/s", "300.0 MB/s"))
        failures, _ = compare(base, current, 15)
        self.assertTrue(any("MB/s" in f for f in failures))

    def test_compare_warns_on_missing(self):
        base = parse_bench(FIXTURE)
        current = parse_bench("BenchmarkSegmentWrite-8  200  2500 ns/op  80.0 MB/s  64 B/op  1 allocs/op")
        failures, warnings = compare(base, current, 15)
        self.assertEqual([], failures)
        self.assertTrue(any("missing" in w for w in warnings))

    def test_compare_flags_alloc_growth(self):
        base = parse_bench(FIXTURE)
        current = parse_bench(FIXTURE.replace("7 allocs/op", "12 allocs/op"))
        failures, _ = compare(base, current, 15)
        self.assertTrue(any("allocs/op" in f for f in failures))


if __name__ == "__main__":
    unittest.main()
