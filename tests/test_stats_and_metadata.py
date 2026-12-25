"""Tests for paired-benchmark stats, capability metadata, and proxy hardening helpers.

No model, no network: pure functions and env-default checks only.
"""
import pytest

from boostplugins import stats
from boostplugins.capabilities import metadata, REGISTRY


def test_mcnemar_no_discordant_pairs():
    assert stats.mcnemar_exact_p(0, 0) == 1.0


def test_mcnemar_strong_effect_is_tiny():
    # The published math 0.1.2 result: 97 gained vs 6 lost.
    assert stats.mcnemar_exact_p(97, 6) < 1e-15


def test_mcnemar_symmetric_is_one():
    assert stats.mcnemar_exact_p(5, 5) == 1.0


def test_wilson_interval_contains_rate_and_stays_in_bounds():
    lo, hi = stats.wilson_interval(80, 100)
    assert 0.0 <= lo < 0.8 < hi <= 1.0
    assert stats.wilson_interval(0, 0) == (0.0, 1.0)
    with pytest.raises(ValueError):
        stats.wilson_interval(11, 10)


def test_paired_report_counts_and_delta():
    plain = [True, False, False, True]
    boosted = [True, True, False, False]
    r = stats.paired_report(plain, boosted)
    assert r["n"] == 4 and r["gained"] == 1 and r["lost"] == 1
    assert r["delta_pp"] == 0.0 and r["mcnemar_p"] == 1.0
    with pytest.raises(ValueError):
        stats.paired_report([True], [True, False])


def test_cost_per_gain():
    r = stats.paired_report([False] * 100, [True] * 10 + [False] * 90)
    assert stats.cost_per_gain(r, extra_calls_per_item=6) == pytest.approx(60.0)
    flat = stats.paired_report([True] * 10, [True] * 10)
    assert stats.cost_per_gain(flat, extra_calls_per_item=6) is None


def test_capability_metadata_complete():
    meta = metadata()
    assert set(meta) == set(REGISTRY) == {"math", "code", "check"}
    for entry in meta.values():
        assert entry["summary"] and entry["cost"] and entry["when"]


def test_proxy_rate_limit_off_by_default():
    from boostplugins import proxy

    assert proxy.RATE_LIMIT_RPM == 0
    assert proxy._rate_ok("203.0.113.1") is True


def test_proxy_auth_open_without_key():
    from boostplugins import proxy

    assert proxy.API_KEY == ""  # default: loopback-only, no key required
