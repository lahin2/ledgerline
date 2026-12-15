"""Console entrypoint for the Ledgerline risk HTTP service."""

from __future__ import annotations

from .server import main


def run() -> None:
    """Run the scoring server (kept as a stable console-script target)."""
    main()


if __name__ == "__main__":
    run()
