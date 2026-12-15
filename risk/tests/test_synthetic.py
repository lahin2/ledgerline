from __future__ import annotations

import numpy as np
import pytest

from ledgerline_risk.features import FEATURE_DIM
from ledgerline_risk.synthetic import generate_synthetic_dataset


def test_synthetic_dataset_shapes_and_dtypes() -> None:
    dataset = generate_synthetic_dataset(n_samples=256, seed=7)
    assert len(dataset) == 256
    assert dataset.features.shape == (256, FEATURE_DIM)
    assert dataset.labels.shape == (256,)
    assert dataset.features.dtype == np.float32
    assert dataset.labels.dtype == np.float32
    assert np.isfinite(dataset.features).all()
    assert set(np.unique(dataset.labels)).issubset({0.0, 1.0})


def test_synthetic_dataset_is_deterministic() -> None:
    first = generate_synthetic_dataset(n_samples=128, seed=123)
    second = generate_synthetic_dataset(n_samples=128, seed=123)
    third = generate_synthetic_dataset(n_samples=128, seed=124)
    assert np.array_equal(first.features, second.features)
    assert np.array_equal(first.labels, second.labels)
    assert not np.array_equal(first.features, third.features)


def test_synthetic_dataset_contains_both_classes() -> None:
    dataset = generate_synthetic_dataset(n_samples=2048, seed=42)
    positive_rate = float(dataset.labels.mean())
    assert 0.05 < positive_rate < 0.5


def test_synthetic_dataset_rejects_non_positive_sample_count() -> None:
    with pytest.raises(ValueError, match="positive"):
        generate_synthetic_dataset(n_samples=0)
