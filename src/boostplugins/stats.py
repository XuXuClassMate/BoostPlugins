"""Paired-benchmark statistics for capability claims (pure stdlib).

BoostPlugins only promotes a change to the defaults when a paired comparison
clears the noise bar (see BENCHMARKS.md). These helpers make that bar
computable from per-item results, so every claim can ship its evidence:

    from boostplugins.stats import paired_report
    report = paired_report(plain=[True, False, ...], boosted=[True, True, ...])
    # {"n": ..., "plain_rate": ..., "boosted_rate": ..., "delta_pp": ...,
    #  "gained": ..., "lost": ..., "mcnemar_p": ..., "plain_ci": (lo, hi), ...}

No model calls, no I/O: deterministic functions of the win/loss table.
"""
from __future__ import annotations

import math

__all__ = ["wilson_interval", "mcnemar_exact_p", "paired_report", "cost_per_gain"]


def wilson_interval(successes: int, n: int, z: float = 1.959964) -> tuple[float, float]:
    """Wilson score interval for a binomial rate (default 95%)."""
    if n <= 0:
        return (0.0, 1.0)
    if not 0 <= successes <= n:
        raise ValueError("successes must be within [0, n]")
    p = successes / n
    denom = 1 + z * z / n
    centre = (p + z * z / (2 * n)) / denom
    half = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / denom
    return (max(0.0, centre - half), min(1.0, centre + half))


def mcnemar_exact_p(gained: int, lost: int) -> float:
    """Two-sided exact McNemar p-value from discordant pairs.

    gained = items only the boosted run passed; lost = only plain passed.
    Under H0 each discordant item is a fair coin.
    """
    if gained < 0 or lost < 0:
        raise ValueError("counts must be non-negative")
    n = gained + lost
    if n == 0:
        return 1.0
    k = min(gained, lost)
    tail = sum(math.comb(n, i) for i in range(k + 1)) / 2**n
    return min(1.0, 2 * tail)


def paired_report(plain, boosted) -> dict:
    """Compare two per-item boolean result lists on the SAME items."""
    plain = [bool(x) for x in plain]
    boosted = [bool(x) for x in boosted]
    if len(plain) != len(boosted):
        raise ValueError("paired runs must cover the same items")
    n = len(plain)
    if n == 0:
        raise ValueError("no items")
    gained = sum(1 for a, b in zip(plain, boosted) if b and not a)
    lost = sum(1 for a, b in zip(plain, boosted) if a and not b)
    plain_ok, boosted_ok = sum(plain), sum(boosted)
    return {
        "n": n,
        "plain_rate": plain_ok / n,
        "boosted_rate": boosted_ok / n,
        "delta_pp": 100 * (boosted_ok - plain_ok) / n,
        "gained": gained,
        "lost": lost,
        "mcnemar_p": mcnemar_exact_p(gained, lost),
        "plain_ci": wilson_interval(plain_ok, n),
        "boosted_ci": wilson_interval(boosted_ok, n),
    }


def cost_per_gain(report: dict, extra_calls_per_item: float) -> float | None:
    """Extra model calls spent per net item gained; None if nothing was gained.

    Turns "is it worth it" into a number: e.g. code k=5 spends ~6 extra calls
    per item; at +7.3pp that is ~82 extra calls per net solved task.
    """
    net = report["gained"] - report["lost"]
    if net <= 0:
        return None
    return extra_calls_per_item * report["n"] / net
