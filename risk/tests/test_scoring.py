from __future__ import annotations

from pathlib import Path

import pytest
import torch

from ledgerline_risk.features import FEATURE_DIM, FEATURE_NAMES, VelocityTracker
from ledgerline_risk.model import RiskMLP, save_model
from ledgerline_risk.rules import BASE_SCORE
from ledgerline_risk.scoring import (
    DEFAULT_DECLINE_THRESHOLD,
    DEFAULT_REVIEW_THRESHOLD,
    RiskScorer,
    Thresholds,
    score,
)


def _low_risk_tx() -> dict[str, object]:
    return {
        "amount_minor": 1_000,
        "currency": "USD",
        "account_id": "acct-low",
        "counterparty_id": "cp-low",
        "timestamp": "2026-01-02T12:00:00Z",
        "features": {"new_counterparty": 0.0},
    }


def _review_tx() -> dict[str, object]:
    return {
        "amount_minor": 600_000,
        "currency": "BTC",
        "account_id": "acct-review",
        "timestamp": "2026-01-02T12:00:00Z",
        "features": {"new_counterparty": 1.0},
    }


def _decline_tx() -> dict[str, object]:
    return {
        "amount_minor": 10_000_000,
        "currency": "BTC",
        "account_id": "acct-decline",
        "timestamp": "2026-01-02T02:00:00Z",
        "features": {
            "new_counterparty": 1.0,
            "velocity_1h": 50.0,
            "velocity_24h": 500.0,
            "velocity_7d": 5000.0,
        },
    }


def _high_score_model(path: Path) -> Path:
    torch.manual_seed(0)
    model = RiskMLP(input_dim=FEATURE_DIM, hidden_dim=8)
    with torch.no_grad():
        model.net[4].weight.zero_()
        model.net[4].bias.fill_(100.0)
    return save_model(
        model,
        path,
        metadata={"model_version": "test-high", "feature_names": list(FEATURE_NAMES)},
    )


def test_thresholds_validate_ordering_and_bounds() -> None:
    thresholds = Thresholds(review=0.3, decline=0.7)
    assert thresholds.decide(0.29) == "approve"
    assert thresholds.decide(0.3) == "review"
    assert thresholds.decide(0.7) == "decline"
    with pytest.raises(ValueError, match="lower"):
        Thresholds(review=0.8, decline=0.8)
    with pytest.raises(ValueError, match=r"\[0, 1\]"):
        Thresholds(review=-0.1, decline=0.5)
    with pytest.raises(ValueError, match=r"\[0, 1\]"):
        Thresholds(review=0.2, decline=1.1)


def test_fallback_to_rules_when_model_missing(tmp_path: Path) -> None:
    scorer = RiskScorer(model_path=tmp_path / "does-not-exist.pt")
    assert scorer.model_loaded is False
    assert scorer.model_version == "rules-1"
    result = scorer.score(_low_risk_tx())
    assert result["score"] == pytest.approx(BASE_SCORE)
    assert result["decision"] == "approve"
    assert result["reasons"] == []
    assert set(result) == {"score", "decision", "reasons"}


def test_default_threshold_bands_classify_rule_scores() -> None:
    scorer = RiskScorer()
    low = scorer.score(_low_risk_tx())
    review = scorer.score(_review_tx())
    decline = scorer.score(_decline_tx())
    assert low["decision"] == "approve"
    assert review["decision"] == "review"
    assert decline["decision"] == "decline"
    assert DEFAULT_REVIEW_THRESHOLD <= review["score"] < DEFAULT_DECLINE_THRESHOLD
    assert decline["score"] >= DEFAULT_DECLINE_THRESHOLD
    assert "high_amount" in review["reasons"]
    assert "new_counterparty_high_amount" in review["reasons"]


def test_custom_thresholds_are_configurable() -> None:
    strict = RiskScorer(review_threshold=0.01, decline_threshold=0.03)
    assert strict.score(_low_risk_tx())["decision"] == "review"
    lenient = RiskScorer(review_threshold=0.4, decline_threshold=0.99)
    assert lenient.score(_review_tx())["decision"] == "review"
    assert lenient.score(_decline_tx())["decision"] == "decline"


def test_model_file_is_loaded_and_used(tmp_path: Path) -> None:
    path = _high_score_model(tmp_path / "risk.pt")
    scorer = RiskScorer(model_path=path)
    assert scorer.model_loaded is True
    assert scorer.model_version == "test-high"
    result = scorer.score(_low_risk_tx())
    assert result["score"] == pytest.approx(1.0)
    assert result["decision"] == "decline"


def test_module_level_score_uses_rules_and_supports_thresholds(tmp_path: Path) -> None:
    result = score(
        _low_risk_tx(),
        model_path=tmp_path / "missing.pt",
        review_threshold=0.01,
        decline_threshold=0.03,
    )
    assert result["decision"] == "review"
    assert 0.0 <= result["score"] <= 1.0


def test_scorer_tracks_velocity_across_calls() -> None:
    tracker = VelocityTracker()
    scorer = RiskScorer(tracker=tracker)
    tx = _low_risk_tx()
    first = scorer.score(tx)
    second = scorer.score(tx)
    assert first["score"] == pytest.approx(BASE_SCORE)
    assert "rapid_velocity_1h" not in second["reasons"]
    for _ in range(5):
        scorer.score(tx)
    later = scorer.score(tx)
    assert "rapid_velocity_1h" in later["reasons"]
    assert later["score"] > second["score"]
