"""Small PyTorch MLP classifier for fraud probability scoring.

The network maps the fixed feature vector from :mod:`ledgerline_risk.features`
to a single fraud logit. :func:`save_model` and :func:`load_model` serialize the
weights together with input dimensions and metadata in one portable file.
"""

from __future__ import annotations

from collections.abc import Mapping
from pathlib import Path
from typing import Any, cast

import torch
from torch import nn

from .features import FEATURE_DIM

DEFAULT_HIDDEN_DIM = 16
DEFAULT_MODEL_VERSION = "mlp-1"


class RiskMLP(nn.Module):
    """Two-hidden-layer MLP producing one fraud logit per transaction vector."""

    def __init__(self, input_dim: int = FEATURE_DIM, hidden_dim: int = DEFAULT_HIDDEN_DIM) -> None:
        super().__init__()
        if input_dim <= 0:
            raise ValueError("input_dim must be positive")
        if hidden_dim <= 0:
            raise ValueError("hidden_dim must be positive")
        self.input_dim = input_dim
        self.hidden_dim = hidden_dim
        self.net = nn.Sequential(
            nn.Linear(input_dim, hidden_dim),
            nn.ReLU(),
            nn.Linear(hidden_dim, hidden_dim),
            nn.ReLU(),
            nn.Linear(hidden_dim, 1),
        )

    def forward(self, features: torch.Tensor) -> torch.Tensor:
        """Return ``(batch, 1)`` fraud logits for ``(batch, input_dim)`` features."""
        if features.ndim != 2:
            raise ValueError(f"expected 2D feature batch, got shape {tuple(features.shape)}")
        if features.shape[1] != self.input_dim:
            raise ValueError(
                f"expected {self.input_dim} features, got {features.shape[1]}"
            )
        return cast(torch.Tensor, self.net(features))

    def predict_proba(self, features: torch.Tensor) -> torch.Tensor:
        """Return fraud probabilities in ``[0, 1]`` by applying sigmoid to logits."""
        return torch.sigmoid(self.forward(features))


def save_model(
    model: RiskMLP,
    path: str | Path,
    *,
    metadata: Mapping[str, Any] | None = None,
) -> Path:
    """Save model weights, dimensions, and metadata to ``path`` and return it."""
    target = Path(path)
    target.parent.mkdir(parents=True, exist_ok=True)
    payload: dict[str, Any] = {
        "state_dict": model.state_dict(),
        "input_dim": model.input_dim,
        "hidden_dim": model.hidden_dim,
        "metadata": dict(metadata or {}),
    }
    torch.save(payload, target)
    return target


def load_model(path: str | Path) -> tuple[RiskMLP, dict[str, Any]]:
    """Load a model saved by :func:`save_model`.

    Returns the model in eval mode together with its metadata dictionary.
    Raises :class:`FileNotFoundError` if ``path`` does not exist.
    """
    source = Path(path)
    if not source.exists():
        raise FileNotFoundError(f"model file not found: {source}")
    payload = torch.load(source, map_location="cpu", weights_only=True)
    input_dim = int(payload["input_dim"])
    hidden_dim = int(payload["hidden_dim"])
    model = RiskMLP(input_dim=input_dim, hidden_dim=hidden_dim)
    model.load_state_dict(payload["state_dict"])
    model.eval()
    metadata = dict(payload.get("metadata") or {})
    return model, metadata
