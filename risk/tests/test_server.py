from __future__ import annotations

from pathlib import Path

import pytest
import torch
from fastapi.testclient import TestClient

from ledgerline_risk.features import FEATURE_DIM, FEATURE_NAMES
from ledgerline_risk.model import RiskMLP, save_model
from ledgerline_risk.scoring import RiskScorer
from ledgerline_risk.server import create_app


def _client() -> TestClient:
    return TestClient(create_app(RiskScorer()))


def test_healthz_reports_model_version() -> None:
    response = _client().get("/healthz")
    assert response.status_code == 200
    assert response.json() == {"status": "ok", "model_version": "rules-1"}


def test_score_endpoint_matches_contract_shape() -> None:
    response = _client().post(
        "/v1/risk/score",
        json={
            "amount": {"amount_minor": 1_000, "currency": "USD"},
            "destination_wallet_id": "wallet-1",
            "source_reference": "charge-ref",
            # Pin a daytime UTC timestamp so the off_hours rule (23:00-05:00 UTC)
            # cannot change the expected score depending on when the suite runs.
            "timestamp": "2026-01-02T12:00:00Z",
        },
    )
    assert response.status_code == 200
    body = response.json()
    assert body["score"] == pytest.approx(0.12)
    assert body["decision"] == "approve"
    assert body["reasons"] == ["new_counterparty"]
    assert body["model_version"] == "rules-1"
    assert body["latency_ms"] >= 0


def test_score_endpoint_declines_high_risk_transaction() -> None:
    response = _client().post(
        "/v1/risk/score",
        json={
            "amount": {"amount_minor": 10_000_000, "currency": "BTC"},
            "source_wallet_id": "wallet-1",
            "destination_wallet_id": "wallet-2",
            "timestamp": "2026-01-02T02:00:00Z",
            "features": {
                "new_counterparty": 1.0,
                "velocity_1h": 50.0,
                "velocity_24h": 500.0,
                "velocity_7d": 5000.0,
            },
        },
    )
    assert response.status_code == 200
    body = response.json()
    assert body["score"] == 1.0
    assert body["decision"] == "decline"
    assert "high_amount" in body["reasons"]


def test_score_endpoint_rejects_malformed_request() -> None:
    response = _client().post("/v1/risk/score", json={"currency": "USD"})
    assert response.status_code == 422

    response = _client().post(
        "/v1/risk/score",
        json={"amount": {"amount_minor": -5, "currency": "USD"}},
    )
    assert response.status_code == 422


def test_score_endpoint_uses_injected_model(tmp_path: Path) -> None:
    torch.manual_seed(0)
    model = RiskMLP(input_dim=FEATURE_DIM)
    with torch.no_grad():
        model.net[4].weight.zero_()
        model.net[4].bias.fill_(100.0)
    path = save_model(
        model,
        tmp_path / "model.pt",
        metadata={"model_version": "mlp-test", "feature_names": list(FEATURE_NAMES)},
    )
    client = TestClient(create_app(RiskScorer(model_path=path)))
    response = client.post(
        "/v1/risk/score",
        json={"amount": {"amount_minor": 1_000, "currency": "USD"}},
    )
    assert response.status_code == 200
    body = response.json()
    assert body["model_version"] == "mlp-test"
    assert body["decision"] == "decline"
    assert body["score"] == 1.0
