"""Minimal HTTP surface for the risk scorer.

Exposes ``POST /v1/risk/score`` so the Go engine (or a local client) can obtain
a fraud score before committing a ledger write. The request accepts the same
``Money`` and wallet/account fields used by the protobuf and OpenAPI contracts;
unknown fields are preserved and ignored by feature extraction.
"""

from __future__ import annotations

import os
import time
from typing import Any

from fastapi import FastAPI, HTTPException
from pydantic import BaseModel, ConfigDict, Field

from .scoring import (
    DECLINE_THRESHOLD_ENV,
    DEFAULT_DECLINE_THRESHOLD,
    DEFAULT_REVIEW_THRESHOLD,
    REVIEW_THRESHOLD_ENV,
    Decision,
    RiskScorer,
    _env_float,
)

HOST_ENV = "LEDGERLINE_RISK_HOST"
PORT_ENV = "LEDGERLINE_RISK_PORT"
DEFAULT_HOST = "127.0.0.1"
DEFAULT_PORT = 8090


class Money(BaseModel):
    """Amount in minor units plus its ISO-4217 or asset currency code."""

    amount_minor: int = Field(ge=0)
    currency: str = Field(min_length=3, max_length=10)


class ScoreRequest(BaseModel):
    """Scoring request mirroring the charge/transfer contract fields."""

    model_config = ConfigDict(extra="allow")

    amount: Money | None = None
    amount_minor: int | None = None
    currency: str | None = None
    account_id: str | None = None
    source_wallet_id: str | None = None
    destination_wallet_id: str | None = None
    counterparty_id: str | None = None
    source_reference: str | None = None
    timestamp: str | int | float | None = None
    features: dict[str, float] | None = None

    def to_transaction(self) -> dict[str, Any]:
        """Return a plain transaction dict for feature extraction."""
        return self.model_dump(exclude_none=True)


class ScoreResponse(BaseModel):
    """Scoring response with audit metadata."""

    score: float = Field(ge=0.0, le=1.0)
    decision: Decision
    reasons: list[str]
    model_version: str
    latency_ms: int = Field(ge=0)


def _env_threshold(name: str, default: float) -> float:
    """Read a threshold from the environment, defaulting on absence."""
    return _env_float(name, default)


def _default_scorer() -> RiskScorer:
    """Build a scorer configured from environment variables."""
    return RiskScorer(
        review_threshold=_env_threshold(REVIEW_THRESHOLD_ENV, DEFAULT_REVIEW_THRESHOLD),
        decline_threshold=_env_threshold(DECLINE_THRESHOLD_ENV, DEFAULT_DECLINE_THRESHOLD),
    )


def create_app(scorer: RiskScorer | None = None) -> FastAPI:
    """Create the FastAPI application, optionally with an injected scorer."""
    active = scorer or _default_scorer()
    app = FastAPI(
        title="Ledgerline Risk",
        version="0.1.0",
        description="Fraud scoring for charges and transfers before ledger writes.",
    )

    @app.get("/healthz")
    def healthz() -> dict[str, str]:
        """Liveness probe including the active scorer version."""
        return {"status": "ok", "model_version": active.model_version}

    @app.post("/v1/risk/score", response_model=ScoreResponse)
    def score_transaction(request: ScoreRequest) -> ScoreResponse:
        """Score one transaction and return its decision and reason codes."""
        started = time.perf_counter()
        try:
            result = active.score(request.to_transaction())
        except ValueError as exc:
            raise HTTPException(status_code=422, detail=str(exc)) from exc
        latency_ms = int(round((time.perf_counter() - started) * 1000))
        return ScoreResponse(
            score=result["score"],
            decision=result["decision"],
            reasons=result["reasons"],
            model_version=active.model_version,
            latency_ms=latency_ms,
        )

    return app


app = create_app()


def main() -> None:
    """Run the HTTP server with uvicorn using environment configuration."""
    import uvicorn

    host = os.environ.get(HOST_ENV, DEFAULT_HOST)
    port = int(os.environ.get(PORT_ENV, str(DEFAULT_PORT)))
    uvicorn.run(app, host=host, port=port)


if __name__ == "__main__":
    main()
