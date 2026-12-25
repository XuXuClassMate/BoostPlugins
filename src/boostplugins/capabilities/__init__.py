"""Capability plugins, each on its own import path.

Every capability module exposes:

    NAME      short id used by the proxy (e.g. "math")
    SUMMARY   one-line description
    COST      what a call spends (model calls / sandbox runs), for cost-aware routing
    WHEN      when this capability is worth its cost
    run       the capability entry point (== the matching boostplugins.plugin_* function)

To add a capability, drop a module here that exposes those three names and add it to
REGISTRY below. ``route(prompt)`` (from the shared core) decides which capability a
request should use.
"""
from .._core import route
from . import math, code, check

REGISTRY = {m.NAME: m for m in (math, code, check)}


def capabilities():
    """Return {name: module} for every registered capability."""
    return dict(REGISTRY)


def metadata():
    """Return {name: {summary, cost, when}} — declarative registry for UIs and routers."""
    return {
        name: {
            "summary": getattr(m, "SUMMARY", ""),
            "cost": getattr(m, "COST", ""),
            "when": getattr(m, "WHEN", ""),
        }
        for name, m in REGISTRY.items()
    }


__all__ = ["route", "REGISTRY", "capabilities", "metadata", "math", "code", "check"]
