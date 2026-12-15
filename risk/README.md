# Ledgerline Risk

PyTorch-based fraud scoring service. The Go engine calls this service
**before** any ledger write and only posts journal entries when the returned
decision is `approve`.

## Architecture

```
transaction dict
      │
      ▼
features.extract_features ──▶ 8-dim numeric vector + audit snapshot
      │                         (VelocityTracker enriches per-account history)
      ├──────────────▶ rules.evaluate_rules ──▶ reasons + fallback score
      │
      ▼
model.RiskMLP (if weights file exists) ──▶ fraud probability in [0, 1]
      │
      ▼
scoring.RiskScorer ──▶ {score, decision, reasons}
      │
      ▼
server.py FastAPI: POST /v1/risk/score
```

| Module | Purpose |
| ------ | ------- |
| `features.py` | Turn a transaction dict into a fixed-order feature vector; per-account velocity windows and new-counterparty detection via `VelocityTracker`. |
| `rules.py` | Deterministic additive rule scorer and reason codes. Always evaluated for explanations and used as the scorer fallback. |
| `model.py` | Two-hidden-layer PyTorch MLP (`RiskMLP`) plus `save_model`/`load_model` round-tripping weights, dimensions, and metadata. |
| `synthetic.py` | Seeded synthetic feature/label generator for reproducible training. |
| `training.py` / `scripts/train.py` | Deterministic mini-batch training loop and CLI that writes a weights artifact. |
| `scoring.py` | `score(transaction)` API, configurable decision thresholds, model loading, and rule fallback. |
| `server.py` | Minimal FastAPI HTTP surface (`POST /v1/risk/score`, `GET /healthz`). |

## Features

Every transaction maps to the fixed 8-dimensional vector below. The order is
frozen by `FEATURE_NAMES` and stored in model metadata.

| Feature | Definition |
| ------- | ---------- |
| `amount_log` | `ln(1 + |amount_minor|)` (compresses heavy-tailed amounts). |
| `currency_risk` | `0.0` for major fiat, `0.8` for known crypto assets, `0.5` otherwise. |
| `velocity_1h` | Prior events for the account in the trailing 1 hour. |
| `velocity_24h` | Prior events in the trailing 24 hours. |
| `velocity_7d` | Prior events in the trailing 7 days. |
| `hour_sin` | `sin(θ)` where `θ = 2π · hour_fraction / 24`. |
| `hour_cos` | `cos(θ)`; together with `hour_sin` gives a cyclic time-of-day encoding. |
| `new_counterparty` | `1.0` when the counterparty has not been seen for the account, else `0.0` (or `0.0` when absent). |

`hour_fraction = hour + minute/60 + second/3600`. Velocity counts only prior
events, then the observed transaction is recorded so later calls see it.
Optional caller-provided `features` overrides replace computed values (useful
when an upstream service already enriched the snapshot).

## Model

The classifier is a small MLP with ReLU activations:

```
z = W3 · ReLU(W2 · ReLU(W1 · x + b1) + b2) + b3
p = σ(z) = 1 / (1 + e^(-z))
```

with dimensions `8 → 16 → 16 → 1` by default and mean binary cross-entropy
loss on the logit (`BCEWithLogitsLoss`):

```
L = -[ y · log σ(z) + (1 - y) · log(1 - σ(z)) ]
```

Training uses Adam with weight decay on deterministic synthetic data (seeded
NumPy sampling, labels drawn from a fixed logistic risk model, then seeded
mini-batch shuffles). Model weights, dimensions, feature names, hyperparameters,
and loss metadata are saved in one `.pt` checkpoint.

## Decisions and thresholds

Scores are clamped to `[0, 1]` and mapped to decisions by two configurable
thresholds (defaults `0.40` review, `0.75` decline):

| Score range | Decision |
| ----------- | -------- |
| `score < review_threshold` | `approve` |
| `review_threshold ≤ score < decline_threshold` | `review` |
| `score ≥ decline_threshold` | `decline` |

Thresholds can be passed to `RiskScorer` / `score(...)` or set with
`LEDGERLINE_RISK_REVIEW_THRESHOLD` and `LEDGERLINE_RISK_DECLINE_THRESHOLD`.

When no model file exists (checked at `model_path` or `LEDGERLINE_RISK_MODEL`),
scoring falls back to the rule engine:

```
score = min(1, 0.02 + Σ weight(triggered_rule))
```

Rule weights cover high amount (`0.25`), very high amount (`0.25`), rapid 1h
velocity (`0.25`), 24h velocity (`0.15`), 7d velocity (`0.10`), new counterparty
(`0.10`), new counterparty with high amount (`0.20`), off-hours (`0.05`), and
high-risk currency (`0.10`). Triggered rule names are always returned in
`reasons` as the audit explanation, whether the score came from the model or the
fallback.

## HTTP API

```http
POST /v1/risk/score
Content-Type: application/json

{
  "amount": {"amount_minor": 1000, "currency": "USD"},
  "destination_wallet_id": "wallet-1",
  "source_reference": "charge-ref"
}
```

```json
{
  "score": 0.12,
  "decision": "approve",
  "reasons": ["new_counterparty"],
  "model_version": "rules-1",
  "latency_ms": 0
}
```

The request accepts the `Money`/wallet/account fields from the protobuf and
OpenAPI contracts plus optional `features`, `account_id`, `counterparty_id`,
and `timestamp`. Malformed requests return `422`.

## Development

```bash
python -m venv .venv
. .venv/Scripts/activate      # Windows
pip install -e ".[model,server,dev]"
pytest
ruff check src tests scripts
mypy src

# Train a model artifact (CPU torch is sufficient)
python scripts/train.py --output models/risk_mlp.pt

# Serve with the trained model
LEDGERLINE_RISK_MODEL=models/risk_mlp.pt python -m ledgerline_risk
```

Use `--index-url https://download.pytorch.org/whl/cpu` when installing the CPU
PyTorch wheel on machines without CUDA.
