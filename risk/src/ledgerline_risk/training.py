"""Training pipeline for the Ledgerline risk MLP.

Training is deterministic: the synthetic dataset and mini-batch shuffling are
both seeded, so the same configuration yields the same weights. The loss is
binary cross-entropy over the fraud logit, which is equivalent to the negative
log-likelihood of a Bernoulli label model.
"""

from __future__ import annotations

import argparse
import json
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Any, cast

import numpy as np
import torch
from torch import nn

from .features import FEATURE_DIM, FEATURE_NAMES
from .model import (
    DEFAULT_HIDDEN_DIM,
    DEFAULT_MODEL_VERSION,
    RiskMLP,
    save_model,
)
from .synthetic import DEFAULT_SAMPLES, DEFAULT_SEED, SyntheticDataset, generate_synthetic_dataset

DEFAULT_EPOCHS = 120
DEFAULT_BATCH_SIZE = 128
DEFAULT_LEARNING_RATE = 5e-3
DEFAULT_WEIGHT_DECAY = 1e-4
DEFAULT_VAL_FRACTION = 0.2
DEFAULT_MODEL_PATH = Path("models/risk_mlp.pt")


@dataclass(frozen=True)
class TrainingConfig:
    """Hyperparameters for :func:`train_model`."""

    epochs: int = DEFAULT_EPOCHS
    batch_size: int = DEFAULT_BATCH_SIZE
    learning_rate: float = DEFAULT_LEARNING_RATE
    hidden_dim: int = DEFAULT_HIDDEN_DIM
    seed: int = DEFAULT_SEED
    weight_decay: float = DEFAULT_WEIGHT_DECAY
    val_fraction: float = DEFAULT_VAL_FRACTION

    def __post_init__(self) -> None:
        if self.epochs <= 0:
            raise ValueError("epochs must be positive")
        if self.batch_size <= 0:
            raise ValueError("batch_size must be positive")
        if self.learning_rate <= 0:
            raise ValueError("learning_rate must be positive")
        if self.hidden_dim <= 0:
            raise ValueError("hidden_dim must be positive")
        if not 0.0 < self.val_fraction < 1.0:
            raise ValueError("val_fraction must be in (0, 1)")


@dataclass(frozen=True)
class TrainingHistory:
    """Per-epoch training and validation losses."""

    train_losses: tuple[float, ...]
    val_losses: tuple[float, ...]

    @property
    def final_train_loss(self) -> float:
        """Return the last recorded training loss."""
        return self.train_losses[-1]

    @property
    def final_val_loss(self) -> float:
        """Return the last recorded validation loss."""
        return self.val_losses[-1]


def _split_indices(
    n_samples: int,
    val_fraction: float,
    seed: int,
) -> tuple[np.ndarray, np.ndarray]:
    """Return deterministic shuffled train/validation index arrays."""
    rng = np.random.default_rng(seed)
    permutation = rng.permutation(n_samples)
    val_size = max(1, int(round(n_samples * val_fraction)))
    train_size = n_samples - val_size
    if train_size <= 0:
        raise ValueError("dataset is too small for the requested validation fraction")
    return permutation[:train_size], permutation[train_size:]


def _batch_loss(
    model: RiskMLP,
    features: torch.Tensor,
    labels: torch.Tensor,
    criterion: nn.Module,
) -> torch.Tensor:
    """Return the mean binary cross-entropy loss for one batch."""
    logits = model(features).squeeze(-1)
    return cast(torch.Tensor, criterion(logits, labels))


def train_model(
    dataset: SyntheticDataset | None = None,
    config: TrainingConfig | None = None,
) -> tuple[RiskMLP, TrainingHistory]:
    """Train a :class:`RiskMLP` and return it with the per-epoch loss history.

    Args:
        dataset: Synthetic feature/label dataset. A deterministic default
            dataset is generated when omitted.
        config: Training hyperparameters. Defaults to :class:`TrainingConfig`.

    Returns:
        The trained model in eval mode and its :class:`TrainingHistory`.

    Raises:
        ValueError: If the dataset has the wrong feature dimension or is empty.
    """
    cfg = config or TrainingConfig()
    data = dataset or generate_synthetic_dataset()
    if data.features.shape[0] == 0:
        raise ValueError("dataset must not be empty")
    if data.features.shape[1] != FEATURE_DIM:
        raise ValueError(
            f"dataset must have {FEATURE_DIM} features, got {data.features.shape[1]}"
        )

    torch.manual_seed(cfg.seed)
    features = torch.as_tensor(np.asarray(data.features), dtype=torch.float32)
    labels = torch.as_tensor(np.asarray(data.labels), dtype=torch.float32)
    train_idx, val_idx = _split_indices(len(data), cfg.val_fraction, cfg.seed)
    train_x, train_y = features[train_idx], labels[train_idx]
    val_x, val_y = features[val_idx], labels[val_idx]

    model = RiskMLP(input_dim=FEATURE_DIM, hidden_dim=cfg.hidden_dim)
    criterion = nn.BCEWithLogitsLoss()
    optimizer = torch.optim.Adam(
        model.parameters(),
        lr=cfg.learning_rate,
        weight_decay=cfg.weight_decay,
    )
    generator = torch.Generator().manual_seed(cfg.seed)

    train_losses: list[float] = []
    val_losses: list[float] = []
    for _ in range(cfg.epochs):
        model.train()
        order = torch.randperm(train_x.shape[0], generator=generator)
        total = 0.0
        for start in range(0, order.numel(), cfg.batch_size):
            batch_idx = order[start : start + cfg.batch_size]
            optimizer.zero_grad()
            loss = _batch_loss(model, train_x[batch_idx], train_y[batch_idx], criterion)
            loss.backward()  # type: ignore[no-untyped-call]
            optimizer.step()
            total += float(loss.item()) * int(batch_idx.numel())
        train_losses.append(total / int(train_x.shape[0]))

        model.eval()
        with torch.no_grad():
            val_losses.append(float(_batch_loss(model, val_x, val_y, criterion).item()))

    model.eval()
    return model, TrainingHistory(
        train_losses=tuple(train_losses),
        val_losses=tuple(val_losses),
    )


def build_metadata(
    config: TrainingConfig,
    history: TrainingHistory,
    dataset: SyntheticDataset,
) -> dict[str, Any]:
    """Build the checkpoint metadata stored next to the model weights."""
    return {
        "model_version": DEFAULT_MODEL_VERSION,
        "feature_names": list(FEATURE_NAMES),
        "config": asdict(config),
        "positive_rate": float(np.mean(dataset.labels)),
        "final_train_loss": history.final_train_loss,
        "final_val_loss": history.final_val_loss,
    }


def main(argv: list[str] | None = None) -> None:
    """CLI entrypoint: train on synthetic data and write a weights artifact."""
    parser = argparse.ArgumentParser(description="Train the Ledgerline fraud-risk MLP.")
    parser.add_argument("--output", type=Path, default=DEFAULT_MODEL_PATH)
    parser.add_argument("--samples", type=int, default=DEFAULT_SAMPLES)
    parser.add_argument("--epochs", type=int, default=DEFAULT_EPOCHS)
    parser.add_argument("--batch-size", type=int, default=DEFAULT_BATCH_SIZE)
    parser.add_argument("--learning-rate", type=float, default=DEFAULT_LEARNING_RATE)
    parser.add_argument("--hidden-dim", type=int, default=DEFAULT_HIDDEN_DIM)
    parser.add_argument("--seed", type=int, default=DEFAULT_SEED)
    args = parser.parse_args(argv)

    config = TrainingConfig(
        epochs=args.epochs,
        batch_size=args.batch_size,
        learning_rate=args.learning_rate,
        hidden_dim=args.hidden_dim,
        seed=args.seed,
    )
    dataset = generate_synthetic_dataset(n_samples=args.samples, seed=args.seed)
    model, history = train_model(dataset, config)
    metadata = build_metadata(config, history, dataset)
    path = save_model(model, args.output, metadata=metadata)
    summary = {
        "model_path": str(path),
        "samples": len(dataset),
        "epochs": config.epochs,
        "final_train_loss": history.final_train_loss,
        "final_val_loss": history.final_val_loss,
    }
    print(json.dumps(summary, indent=2))


if __name__ == "__main__":
    main()
