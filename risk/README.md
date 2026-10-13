# Ledgerline Risk

PyTorch-based fraud scoring service. The Go engine calls this service
**before** any ledger write and only posts journal entries when the returned
decision is `allow`.

> Day 1 scaffold. The scorer, feature pipeline, and gRPC server are not
> implemented yet; see `docs/architecture.md` for the `RiskService` contract
> and the `risk_decisions` schema.

## Development

```bash
python -m venv .venv
. .venv/Scripts/activate      # Windows
pip install -e ".[model,dev]"
pytest
```
