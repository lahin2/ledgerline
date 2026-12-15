from __future__ import annotations

import math

import numpy as np
import pytest
import torch

from ledgerline_risk.features import FEATURE_DIM
from ledgerline_risk.model import RiskMLP
from ledgerline_risk.synthetic import SyntheticDataset, generate_synthetic_dataset
from ledgerline_risk.training import TrainingConfig, train_model


def test_training_reduces_loss_and_produces_usable_model() -> None:
    dataset = generate_synthetic_dataset(n_samples=256, seed=11)
    config = TrainingConfig(epochs=8, batch_size=64, seed=11)
    model, history = train_model(dataset, config)
    assert isinstance(model, RiskMLP)
    assert model.training is False
    assert len(history.train_losses) == 8
    assert len(history.val_losses) == 8
    assert all(math.isfinite(loss) for loss in history.train_losses)
    assert all(math.isfinite(loss) for loss in history.val_losses)
    assert history.final_train_loss < history.train_losses[0]

    with torch.no_grad():
        probs = model.predict_proba(torch.from_numpy(dataset.features[:4]))
    assert probs.shape == (4, 1)
    assert ((probs >= 0.0) & (probs <= 1.0)).all()


def test_training_is_deterministic() -> None:
    dataset = generate_synthetic_dataset(n_samples=128, seed=5)
    config = TrainingConfig(epochs=3, batch_size=32, seed=5)
    first, first_history = train_model(dataset, config)
    second, second_history = train_model(dataset, config)
    assert first_history == second_history
    for key, value in first.state_dict().items():
        assert torch.equal(value, second.state_dict()[key])


def test_invalid_training_config_is_rejected() -> None:
    with pytest.raises(ValueError, match="epochs"):
        TrainingConfig(epochs=0)
    with pytest.raises(ValueError, match="val_fraction"):
        TrainingConfig(val_fraction=1.0)


def test_training_rejects_wrong_feature_dimension() -> None:
    bad = SyntheticDataset(
        features=np.zeros((4, FEATURE_DIM + 1), dtype=np.float32),
        labels=np.zeros((4,), dtype=np.float32),
    )
    with pytest.raises(ValueError, match="features"):
        train_model(bad, TrainingConfig(epochs=1))
