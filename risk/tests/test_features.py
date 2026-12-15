from __future__ import annotations

import math
from datetime import UTC, datetime, timedelta

import pytest

from ledgerline_risk.features import (
    FEATURE_DIM,
    FEATURE_NAMES,
    VelocityTracker,
    currency_risk,
    extract_features,
)


def _base_transaction(**overrides: object) -> dict[str, object]:
    tx: dict[str, object] = {
        "amount_minor": 5000,
        "currency": "USD",
        "account_id": "acct-1",
        "counterparty_id": "cp-1",
        "timestamp": "2026-01-02T12:00:00Z",
    }
    tx.update(overrides)
    return tx


def test_feature_vector_has_fixed_shape_and_order() -> None:
    features = extract_features(_base_transaction())
    vector = features.as_vector()
    assert len(FEATURE_NAMES) == FEATURE_DIM
    assert len(vector) == FEATURE_DIM
    assert all(math.isfinite(value) for value in vector)
    snapshot = features.as_dict()
    for name in FEATURE_NAMES:
        assert name in snapshot
    assert snapshot["currency"] == "USD"
    assert snapshot["hour_of_day"] == 12


def test_nested_money_shape_and_amount_log() -> None:
    tx = {
        "amount": {"amount_minor": 100_000, "currency": "EUR"},
        "account_id": "acct-2",
        "timestamp": 1_767_355_200,
    }
    features = extract_features(tx)
    assert math.isclose(features.amount_log, math.log1p(100_000))
    assert features.currency == "EUR"
    assert features.currency_risk == 0.0


def test_missing_amount_raises() -> None:
    with pytest.raises(ValueError, match="amount_minor"):
        extract_features({"currency": "USD"})


def test_currency_risk_tiers() -> None:
    assert currency_risk("USD") == 0.0
    assert currency_risk("usd") == 0.0
    assert currency_risk("XYZ") == 0.5
    assert currency_risk("BTC") == 0.8
    assert currency_risk(None) == 0.5


def test_hour_of_day_cyclic_encoding() -> None:
    midnight = extract_features(_base_transaction(timestamp="2026-01-02T00:00:00Z"))
    noon = extract_features(_base_transaction(timestamp="2026-01-02T12:00:00Z"))
    assert math.isclose(midnight.hour_sin, 0.0, abs_tol=1e-9)
    assert math.isclose(midnight.hour_cos, 1.0, abs_tol=1e-9)
    assert math.isclose(noon.hour_sin, 0.0, abs_tol=1e-9)
    assert math.isclose(noon.hour_cos, -1.0, abs_tol=1e-9)


def test_velocity_windows_count_prior_events_per_account() -> None:
    tracker = VelocityTracker()
    start = datetime(2026, 1, 1, 12, 0, tzinfo=UTC)

    first = extract_features(
        {"amount_minor": 100, "currency": "USD", "account_id": "a", "timestamp": start},
        tracker=tracker,
    )
    assert (first.velocity_1h, first.velocity_24h, first.velocity_7d) == (0.0, 0.0, 0.0)

    extract_features(
        {
            "amount_minor": 100,
            "currency": "USD",
            "account_id": "a",
            "timestamp": start + timedelta(minutes=10),
        },
        tracker=tracker,
    )
    extract_features(
        {
            "amount_minor": 100,
            "currency": "USD",
            "account_id": "a",
            "timestamp": start + timedelta(hours=3),
        },
        tracker=tracker,
    )
    extract_features(
        {
            "amount_minor": 100,
            "currency": "USD",
            "account_id": "a",
            "timestamp": start + timedelta(days=3),
        },
        tracker=tracker,
    )

    fourth = extract_features(
        {
            "amount_minor": 100,
            "currency": "USD",
            "account_id": "a",
            "timestamp": start + timedelta(days=3, minutes=5),
        },
        tracker=tracker,
    )
    assert fourth.velocity_1h == 1.0
    assert fourth.velocity_24h == 1.0
    assert fourth.velocity_7d == 4.0

    other_account = extract_features(
        {
            "amount_minor": 100,
            "currency": "USD",
            "account_id": "b",
            "timestamp": start + timedelta(days=3, minutes=6),
        },
        tracker=tracker,
    )
    assert other_account.velocity_7d == 0.0


def test_new_counterparty_flag_transitions() -> None:
    tracker = VelocityTracker()
    tx = _base_transaction(account_id="acct-cp", counterparty_id="cp-new")
    first = extract_features(tx, tracker=tracker)
    second = extract_features(tx, tracker=tracker)
    third = extract_features(
        _base_transaction(account_id="acct-cp", counterparty_id="cp-other"),
        tracker=tracker,
    )
    assert first.new_counterparty == 1.0
    assert second.new_counterparty == 0.0
    assert third.new_counterparty == 1.0


def test_no_counterparty_is_not_flagged_new() -> None:
    tx = {
        "amount_minor": 100,
        "currency": "USD",
        "account_id": "acct-no-cp",
        "timestamp": "2026-01-02T12:00:00Z",
    }
    features = extract_features(tx)
    assert features.new_counterparty == 0.0


def test_record_false_does_not_update_tracker() -> None:
    tracker = VelocityTracker()
    tx = _base_transaction(account_id="acct-ro")
    extract_features(tx, tracker=tracker, record=False)
    again = extract_features(tx, tracker=tracker, record=False)
    assert again.velocity_1h == 0.0
    assert again.new_counterparty == 1.0


def test_caller_feature_overrides_known_keys() -> None:
    features = extract_features(
        _base_transaction(features={"velocity_24h": 42.0, "unknown": 1.0})
    )
    assert features.velocity_24h == 42.0
