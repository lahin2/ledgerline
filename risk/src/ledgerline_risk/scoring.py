"""Public risk-scoring API with model inference and rule-based fallback.

The scorer is deliberately small and synchronous: the Go engine calls it before
every ledger write and only proceeds when the decision is ``approve``. A trained
:class:`~ledgerline_risk.model.RiskMLP` artifact is used when one is present;
otherwise the deterministic rules in :mod:`ledgerline_risk.rules` provide the
score so the service degrades safely without a model file.
"""

from __future__ import annotations

import math
import os
from collections.abc import Mapping
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path
from typing import Any, Literal, TypedDict

import torch

from .features import (
    TransactionFeatures,
    VelocityTracker,
    extract_features,
)
from .model import RiskMLP, load_model
from .rules import evaluate_rules

Decision = Literal["approve", "review", "decline"]

DEFAULT_REVIEW_THRESHOLD = 0.40
DEFAULT_DECLINE_THRESHOLD = 0.75

RULES_MODEL_VERSION = "rules-1"

MODEL_PATH_ENV = "LEDGERLINE_RISK_MODEL"
REVIEW_THRESHOLD_ENV = "LEDGERLINE_RISK_REVIEW_THRESHOLD"
DECLINE_THRESHOLD_ENV = "LEDGERLINE_RISK_DECLINE_THRESHOLD"


class ScoreResult(TypedDict):
    """Scoring response: bounded fraud probability, decision, and reasons."""

    score: float
    decision: Decision
    reasons: list[str]


@dataclass(frozen=True)
class Thresholds:
    """Score thresholds that map a probability onto a decision band.

    The review band is ``[review, decline)``; scores at or above ``decline``
    are declined. Both thresholds must lie in ``[0, 1]`` with
    ``review < decline`` so the bands are disjoint.
    """

    review: float = DEFAULT_REVIEW_THRESHOLD
    decline: float = DEFAULT_DECLINE_THRESHOLD

    def __post_init__(self) -> None:
        if not 0.0 <= self.review <= 1.0:
            raise ValueError("review threshold must be in [0, 1]")
        if not 0.0 <= self.decline <= 1.0:
            raise ValueError("decline threshold must be in [0, 1]")
        if self.review >= self.decline:
            raise ValueError("review threshold must be lower than decline threshold")

    def decide(self, score: float) -> Decision:
        """Map a bounded fraud probability to ``approve``/``review``/``decline``."""
        if score >= self.decline:
            return "decline"
        if score >= self.review:
            return "review"
        return "approve"


def _env_float(name: str, default: float) -> float:
    """Read an optional float override from the environment."""
    raw = os.environ.get(name)
    if raw is None or raw == "":
        return default
    try:
        return float(raw)
    except ValueError as exc:
        raise ValueError(f"invalid float in {name}: {raw!r}") from exc


class RiskScorer:
    """Score transactions with a trained MLP, falling back to deterministic rules.

    Args:
        model_path: Path to a weights file written by
            :func:`ledgerline_risk.model.save_model`. When ``None``, the
            ``LEDGERLINE_RISK_MODEL`` environment variable is consulted. If the
            resolved file does not exist, the rule-based scorer is used.
        review_threshold: Minimum score for a ``review`` decision.
        decline_threshold: Minimum score for a ``decline`` decision.
        tracker: Shared velocity history. A private tracker is created when
            omitted, which keeps scoring self-contained for one-shot callers.
    """

    def __init__(
        self,
        *,
        model_path: str | Path | None = None,
        review_threshold: float = DEFAULT_REVIEW_THRESHOLD,
        decline_threshold: float = DEFAULT_DECLINE_THRESHOLD,
        tracker: VelocityTracker | None = None,
    ) -> None:
        resolved = model_path if model_path is not None else os.environ.get(MODEL_PATH_ENV)
        self.model_path: Path | None = Path(resolved) if resolved else None
        self.thresholds = Thresholds(review=review_threshold, decline=decline_threshold)
        self.tracker = tracker if tracker is not None else VelocityTracker()

        self._model: RiskMLP | None = None
        self._model_version = RULES_MODEL_VERSION
        if self.model_path is not None and self.model_path.exists():
            model, metadata = load_model(self.model_path)
            self._model = model
            self._model_version = str(
                metadata.get("model_version") or self.model_path.stem
            )

    @property
    def model_loaded(self) -> bool:
        """Return ``True`` when a model artifact was loaded and will be used."""
        return self._model is not None

    @property
    def model_version(self) -> str:
        """Return the model version, or the rule engine version as fallback."""
        return self._model_version

    def _model_score(self, features: TransactionFeatures) -> float:
        """Run the MLP over one feature snapshot and return a bounded probability."""
        if self._model is None:
            raise RuntimeError("model is not loaded")
        batch = torch.tensor([features.as_vector()], dtype=torch.float32)
        with torch.no_grad():
            probability = float(self._model.predict_proba(batch).item())
        if not math.isfinite(probability):
            raise ValueError("model produced a non-finite score")
        return min(1.0, max(0.0, probability))

    def score(
        self,
        transaction: Mapping[str, Any],
        *,
        now: datetime | None = None,
        record: bool = True,
    ) -> ScoreResult:
        """Score ``transaction`` and return its decision and reason codes.

        Args:
            transaction: Plain transaction dict in the protobuf/HTTP shape (see
                :func:`ledgerline_risk.features.extract_features`).
            now: Fallback clock when the transaction has no timestamp.
            record: When ``True``, add this transaction to the velocity history
                so later calls observe it.

        Returns:
            A mapping with ``score`` in ``[0, 1]``, a ``decision`` of
            ``approve``/``review``/``decline``, and the triggered rule
            ``reasons``.

        Raises:
            ValueError: If the transaction is malformed.
        """
        features = extract_features(
            transaction,
            tracker=self.tracker,
            now=now,
            record=record,
        )
        rule_result = evaluate_rules(features)
        score = self._model_score(features) if self._model is not None else rule_result.score
        return ScoreResult(
            score=score,
            decision=self.thresholds.decide(score),
            reasons=list(rule_result.reasons),
        )


def score(
    transaction: Mapping[str, Any],
    *,
    model_path: str | Path | None = None,
    review_threshold: float | None = None,
    decline_threshold: float | None = None,
    tracker: VelocityTracker | None = None,
    now: datetime | None = None,
    record: bool = True,
) -> ScoreResult:
    """One-shot scoring helper equivalent to constructing a :class:`RiskScorer`.

    Thresholds default to the ``LEDGERLINE_RISK_*_THRESHOLD`` environment
    variables when set, otherwise to :data:`DEFAULT_REVIEW_THRESHOLD` and
    :data:`DEFAULT_DECLINE_THRESHOLD`.

    Example:
        >>> score({"amount_minor": 1000, "currency": "USD"})
        {'score': 0.02, 'decision': 'approve', 'reasons': []}
    """
    scorer = RiskScorer(
        model_path=model_path,
        review_threshold=(
            review_threshold
            if review_threshold is not None
            else _env_float(REVIEW_THRESHOLD_ENV, DEFAULT_REVIEW_THRESHOLD)
        ),
        decline_threshold=(
            decline_threshold
            if decline_threshold is not None
            else _env_float(DECLINE_THRESHOLD_ENV, DEFAULT_DECLINE_THRESHOLD)
        ),
        tracker=tracker,
    )
    return scorer.score(transaction, now=now, record=record)
