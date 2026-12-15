"""Deterministic synthetic training data for the risk MLP.

The generator samples feature vectors from the same space produced by
:func:`ledgerline_risk.features.extract_features` and assigns fraud labels from
a fixed logistic risk model. Re-running with the same seed always yields the
same arrays, which keeps model training reproducible.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import cast

import numpy as np

from .features import FEATURE_DIM

DEFAULT_SAMPLES = 4096
DEFAULT_SEED = 42


@dataclass(frozen=True)
class SyntheticDataset:
    """Feature matrix and fraud labels produced by the synthetic generator."""

    features: np.ndarray
    labels: np.ndarray

    def __len__(self) -> int:
        """Return the number of samples in the dataset."""
        return int(self.features.shape[0])


def _sigmoid(values: np.ndarray) -> np.ndarray:
    """Numerically stable logistic sigmoid over a NumPy array."""
    return cast(np.ndarray, 1.0 / (1.0 + np.exp(-np.clip(values, -60.0, 60.0))))


def generate_synthetic_dataset(
    n_samples: int = DEFAULT_SAMPLES,
    seed: int = DEFAULT_SEED,
) -> SyntheticDataset:
    """Generate deterministic synthetic feature vectors and binary fraud labels.

    Args:
        n_samples: Number of rows to generate; must be positive.
        seed: Seed for :class:`numpy.random.Generator` so output is reproducible.

    Returns:
        A :class:`SyntheticDataset` with ``features`` of shape
        ``(n_samples, FEATURE_DIM)`` and ``labels`` of shape ``(n_samples,)``,
        both ``float32``.
    """
    if n_samples <= 0:
        raise ValueError("n_samples must be positive")
    rng = np.random.default_rng(seed)

    amount_log = np.clip(rng.normal(8.5, 2.0, n_samples), 0.0, 20.0)
    currency_tier = rng.choice(
        np.array([0.0, 0.5, 0.8], dtype=np.float32),
        size=n_samples,
        p=[0.75, 0.17, 0.08],
    )
    velocity_1h = np.clip(rng.poisson(1.2, n_samples), 0, 20).astype(np.float32)
    velocity_24h = np.clip(
        velocity_1h + rng.poisson(3.5, n_samples), 0, 80
    ).astype(np.float32)
    velocity_7d = np.clip(
        velocity_24h + rng.poisson(8.0, n_samples), 0, 300
    ).astype(np.float32)
    hour = rng.integers(0, 24, n_samples)
    angle = 2.0 * np.pi * hour.astype(np.float64) / 24.0
    hour_sin = np.sin(angle).astype(np.float32)
    hour_cos = np.cos(angle).astype(np.float32)
    new_counterparty = (rng.random(n_samples) < 0.18).astype(np.float32)

    features = np.column_stack(
        [
            amount_log,
            currency_tier,
            velocity_1h,
            velocity_24h,
            velocity_7d,
            hour_sin,
            hour_cos,
            new_counterparty,
        ]
    ).astype(np.float32)
    if features.shape[1] != FEATURE_DIM:
        raise AssertionError("synthetic feature matrix does not match FEATURE_DIM")

    off_hours = ((hour >= 23) | (hour < 5)).astype(np.float32)
    high_new_counterparty = new_counterparty * (
        amount_log >= np.log1p(100_000)
    ).astype(np.float32)
    logits = (
        -3.1
        + 0.32 * (amount_log - 8.5)
        + 0.45 * velocity_1h
        + 0.06 * velocity_24h
        + 0.012 * velocity_7d
        + 1.2 * new_counterparty
        + 0.9 * high_new_counterparty
        + 0.9 * currency_tier
        + 0.5 * off_hours
    )
    probabilities = _sigmoid(logits)
    labels = (rng.random(n_samples) < probabilities).astype(np.float32)
    return SyntheticDataset(features=features, labels=labels)
