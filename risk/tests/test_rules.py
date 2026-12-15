from __future__ import annotations

import math

import pytest

from ledgerline_risk.features import TransactionFeatures
from ledgerline_risk.rules import (
    BASE_SCORE,
    evaluate_rules,
    rule_score,
)


def _features(**overrides: float | int) -> TransactionFeatures:
    values: dict[str, float | int] = {
        "amount_log": math.log1p(1000),
        "currency_risk": 0.0,
        "velocity_1h": 0.0,
        "velocity_24h": 1.0,
        "velocity_7d": 2.0,
        "hour_sin": 0.0,
        "hour_cos": 1.0,
        "new_counterparty": 0.0,
        "hour_of_day": 12,
        "currency": "USD",
    }
    values.update(overrides)
    return TransactionFeatures(**values)  # type: ignore[arg-type]


def test_low_risk_transaction_only_scores_baseline() -> None:
    result = evaluate_rules(_features())
    assert result.score == pytest.approx(BASE_SCORE)
    assert result.reasons == ()


def test_high_amount_triggers_amount_reasons() -> None:
    result = evaluate_rules(_features(amount_log=math.log1p(6_000_000)))
    assert "high_amount" in result.reasons
    assert "very_high_amount" in result.reasons
    assert result.score > BASE_SCORE


def test_new_counterparty_high_amount_triggers_both_reasons() -> None:
    result = evaluate_rules(
        _features(amount_log=math.log1p(150_000), new_counterparty=1.0)
    )
    assert "new_counterparty" in result.reasons
    assert "new_counterparty_high_amount" in result.reasons
    assert result.score > 0.3


def test_velocity_rules_use_window_thresholds() -> None:
    result = evaluate_rules(
        _features(velocity_1h=5.0, velocity_24h=20.0, velocity_7d=100.0)
    )
    assert result.reasons == (
        "rapid_velocity_1h",
        "high_velocity_24h",
        "high_velocity_7d",
    )
    assert result.score <= 1.0


def test_off_hours_and_high_risk_currency() -> None:
    late = evaluate_rules(_features(hour_of_day=23))
    early = evaluate_rules(_features(hour_of_day=2))
    crypto = evaluate_rules(_features(currency_risk=0.8, currency="BTC"))
    assert late.reasons == ("off_hours",)
    assert early.reasons == ("off_hours",)
    assert crypto.reasons == ("high_risk_currency",)
    assert crypto.score > late.score


def test_score_is_clamped_to_unit_interval() -> None:
    result = evaluate_rules(
        _features(
            amount_log=math.log1p(10_000_000),
            velocity_1h=100.0,
            velocity_24h=1000.0,
            velocity_7d=10000.0,
            new_counterparty=1.0,
            hour_of_day=1,
            currency_risk=1.0,
        )
    )
    assert result.score == 1.0
    assert len(result.reasons) == 9
    assert rule_score(
        _features(
            amount_log=math.log1p(10_000_000),
            velocity_1h=100.0,
            velocity_24h=1000.0,
            velocity_7d=10000.0,
            new_counterparty=1.0,
            hour_of_day=1,
            currency_risk=1.0,
        )
    ) == 1.0
