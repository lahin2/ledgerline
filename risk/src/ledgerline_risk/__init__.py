"""Ledgerline fraud scoring service.

Public API: :func:`ledgerline_risk.scoring.score` returns a bounded fraud score,
a decision (``approve``/``review``/``decline``), and rule-based reason codes.
The HTTP surface lives in :mod:`ledgerline_risk.server`.
"""

from .scoring import Decision, RiskScorer, ScoreResult, Thresholds, score

__version__ = "0.1.0.dev0"

__all__ = [
    "Decision",
    "RiskScorer",
    "ScoreResult",
    "Thresholds",
    "__version__",
    "score",
]
