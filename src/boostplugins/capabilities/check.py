"""Check capability — verifiable instruction following.

Verifiable constraints stated in the request (length, punctuation, case, JSON, lists,
required endings, keyword rules...) are found by ``find_constraints``, the draft answer
is checked against them by ``violations``, and any violations are sent back to the model
to fix. This raises how often the model actually obeys the instructions it was given.

Entry points:
    run(complete, body, msgs, rounds=2) -> (text, [usage, ...])
    find_constraints(prompt) -> [(kind, spec), ...]
    violations(text, constraints) -> [reason, ...]
"""
from .._core import plugin_check as run, find_constraints, violations  # noqa: F401

NAME = "check"
SUMMARY = "Find verifiable constraints, check the draft in code, send violations back to the model to fix."

COST = "1 model call + up to 2 repair calls, only when verifiable constraints are found"
WHEN = "Requests with machine-checkable constraints (length, case, JSON, keywords, endings...)."

__all__ = ["run", "COST", "WHEN", "find_constraints", "violations", "NAME", "SUMMARY"]
