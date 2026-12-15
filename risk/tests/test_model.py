from __future__ import annotations

from pathlib import Path

import pytest
import torch

from ledgerline_risk.features import FEATURE_DIM, FEATURE_NAMES
from ledgerline_risk.model import RiskMLP, load_model, save_model


def test_forward_pass_produces_batch_logits() -> None:
    torch.manual_seed(0)
    model = RiskMLP(input_dim=FEATURE_DIM, hidden_dim=12)
    batch = torch.randn(5, FEATURE_DIM)
    logits = model(batch)
    assert logits.shape == (5, 1)
    assert torch.isfinite(logits).all()


def test_predict_proba_is_bounded() -> None:
    torch.manual_seed(0)
    model = RiskMLP()
    batch = torch.randn(32, FEATURE_DIM) * 10.0
    probs = model.predict_proba(batch)
    assert probs.shape == (32, 1)
    assert (probs >= 0.0).all()
    assert (probs <= 1.0).all()


def test_single_vector_and_wrong_shape_validation() -> None:
    model = RiskMLP(input_dim=FEATURE_DIM)
    with pytest.raises(ValueError, match="2D"):
        model(torch.zeros(FEATURE_DIM))
    with pytest.raises(ValueError, match="expected 8 features"):
        model(torch.zeros(3, FEATURE_DIM + 1))


@pytest.mark.parametrize("kwargs", [{"input_dim": 0}, {"hidden_dim": 0}])
def test_constructor_rejects_non_positive_dimensions(kwargs: dict[str, int]) -> None:
    with pytest.raises(ValueError):
        RiskMLP(**kwargs)


def test_save_and_load_round_trip(tmp_path: Path) -> None:
    torch.manual_seed(1)
    model = RiskMLP(input_dim=FEATURE_DIM, hidden_dim=10)
    metadata = {
        "model_version": "test-v1",
        "feature_names": list(FEATURE_NAMES),
        "epochs": 3,
    }
    path = save_model(model, tmp_path / "nested" / "model.pt", metadata=metadata)
    assert path.exists()

    loaded, loaded_meta = load_model(path)
    assert loaded_meta == metadata
    assert loaded.input_dim == FEATURE_DIM
    assert loaded.hidden_dim == 10
    assert loaded.training is False
    for key, value in model.state_dict().items():
        assert torch.equal(value, loaded.state_dict()[key])

    batch = torch.randn(4, FEATURE_DIM)
    model.eval()
    with torch.no_grad():
        assert torch.allclose(model(batch), loaded(batch))


def test_load_missing_model_raises(tmp_path: Path) -> None:
    with pytest.raises(FileNotFoundError):
        load_model(tmp_path / "missing.pt")
