"""Thin wrapper so ``python scripts/train.py`` trains the risk model."""

from __future__ import annotations

from ledgerline_risk.training import main

if __name__ == "__main__":
    main()
