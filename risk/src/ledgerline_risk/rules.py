"""Deterministic rule-based risk scoring and explanation reason codes.

The rules serve two purposes: they are the fallback scorer when no trained
model artifact is available, and they provide human-readable reason codes for
the audit trail alongside model scores.
"""

from __future__ import annotations

import math
from dataclasses import dataclass

from .features import TransactionFeatures

HIGH_AMOUNT_MINOR = 500_000
VERY_HIGH_AMOUNT_MINOR = 5_000_000
NEW_COUNTERPARTY_HIGH_AMOUNT_MINOR = 100_000

HIGH_AMOUNT_LOG = math.log1p(HIGH_AMOUNT_MINOR)
VERY_HIGH_AMOUNT_LOG = math.log1p(VERY_HIGH_AMOUNT_MINOR)
NEW_COUNTERPARTY_HIGH_AMOUNT_LOG = math.log1p(NEW_COUNTERPARTY_HIGH_AMOUNT_MINOR)

RAPID_VELOCITY_1H = 5.0
HIGH_VELOCITY_24H = 20.0
HIGH_VELOCITY_7D = 100.0
HIGH_RISK_CURRENCY_THRESHOLD = 0.8

BASE_SCORE = 0.02
WEIGHTS: dict[str, float] = {
    "high_amount": 0.25,
    "very_high_amount": 0.25,
    "rapid_velocity_1h": 0.25,
    "high_velocity_24h": 0.15,
    "high_velocity_7d": 0.10,
    "new_counterparty": 0.10,
    "new_counterparty_high_amount": 0.20,
    "off_hours": 0.05,
    "high_risk_currency": 0.10,
}


@dataclass(frozen=True)
class RuleResult:
    """Result of rule evaluation: bounded score plus triggered reason codes."""

    score: float
    reasons: tuple[str, ...]


def evaluate_rules(features: TransactionFeatures) -> RuleResult:
    """Score a feature snapshot with deterministic additive rules.

    Every triggered rule contributes a fixed weight to :data:`BASE_SCORE`, and
    the final score is clamped to ``[0, 1]``. Reason codes are returned in a
    stable evaluation order.
    """
    score = BASE_SCORE
    reasons: list[str] = []

    def trigger(code: str) -> None:
        nonlocal score
        score += WEIGHTS[code]
        reasons.append(code)

    if features.amount_log >= HIGH_AMOUNT_LOG:
        trigger("high_amount")
    if features.amount_log >= VERY_HIGH_AMOUNT_LOG:
        trigger("very_high_amount")
    if features.velocity_1h >= RAPID_VELOCITY_1H:
        trigger("rapid_velocity_1h")
    if features.velocity_24h >= HIGH_VELOCITY_24H:
        trigger("high_velocity_24h")
    if features.velocity_7d >= HIGH_VELOCITY_7D:
        trigger("high_velocity_7d")
    if features.new_counterparty >= 0.5:
        trigger("new_counterparty")
    if (
        features.new_counterparty >= 0.5
        and features.amount_log >= NEW_COUNTERPARTY_HIGH_AMOUNT_LOG
    ):
        trigger("new_counterparty_high_amount")
    if features.hour_of_day >= 23 or features.hour_of_day < 5:
        trigger("off_hours")
    if features.currency_risk >= HIGH_RISK_CURRENCY_THRESHOLD:
        trigger("high_risk_currency")

    return RuleResult(score=min(1.0, max(0.0, score)), reasons=tuple(reasons))


def rule_score(features: TransactionFeatures) -> float:
    """Return only the bounded rule-based score for ``features``."""
    return evaluate_rules(features).score
