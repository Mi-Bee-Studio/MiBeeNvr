#!/usr/bin/env python3
"""Unit tests for tests/ci_shard.py -- run: python3 tests/test_ci_shard.py"""

import unittest

from ci_shard import DEFAULT_WEIGHT, assign, is_p2p, weight_for


class IsP2PTest(unittest.TestCase):
    def test_matches_subtree_only(self):
        self.assertTrue(is_p2p("m/internal/p2psdk"))
        self.assertTrue(is_p2p("m/internal/p2psdk/relay"))
        self.assertFalse(is_p2p("m/internal/p2p"))
        self.assertFalse(is_p2p("m/internal/p2psdkx"))


class WeightTest(unittest.TestCase):
    def test_suffix_match_prefers_longest(self):
        weights = {"tests": 1.0, "tests/integration": 9.0}
        self.assertEqual(weight_for("m/tests", weights), 1.0)
        self.assertEqual(weight_for("m/tests/integration", weights), 9.0)
        self.assertIsNone(weight_for("m/unknown", weights))


class AssignTest(unittest.TestCase):
    def test_every_package_exactly_once(self):
        pkgs = [f"m/p{i}" for i in range(10)] + ["m/internal/p2psdk", "m/internal/p2psdk/tunnel"]
        result = assign(pkgs, 3, {p: 1.0 for p in pkgs})
        flat = [p for shard in result["shards"] for p in shard] + result["p2p"]
        self.assertCountEqual(flat, pkgs)
        self.assertEqual(len(flat), len(set(flat)))

    def test_p2p_kept_off_balanced_shards(self):
        result = assign(["m/a", "m/internal/p2psdk", "m/internal/p2psdk/relay"], 2)
        self.assertEqual(result["p2p"], ["m/internal/p2psdk", "m/internal/p2psdk/relay"])
        self.assertNotIn("m/internal/p2psdk", [p for s in result["shards"] for p in s])

    def test_lpt_balances(self):
        names = ["a", "b", "c", "d", "e", "f"]
        weights = dict(zip(names, [6, 5, 4, 3, 2, 1]))
        result = assign([f"m/{n}" for n in names], 3, weights)
        self.assertEqual([round(t) for t in result["totals"]], [7, 7, 7])

    def test_unknown_packages_reported_and_kept(self):
        result = assign(["m/known", "m/brand-new"], 1, {"known": 5})
        self.assertEqual(result["unknown"], ["m/brand-new"])
        self.assertEqual(result["shards"], [["m/brand-new", "m/known"]])
        self.assertAlmostEqual(result["totals"][0], 5 + DEFAULT_WEIGHT)


if __name__ == "__main__":
    unittest.main()
