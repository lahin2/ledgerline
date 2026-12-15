"""Feature extraction for Ledgerline fraud scoring.

Transactions arrive as plain dictionaries (mirroring the protobuf and HTTP
request shapes). :func:`extract_features` turns one transaction into a fixed
order, numeric feature vector while a :class:`VelocityTracker` supplies
per-account history counts and new-counterparty detection.
"""

from __future__ import annotations

import math
import threading
from collections.abc import Mapping
from dataclasses import dataclass
from datetime import UTC, datetime
from typing import Any

FEATURE_NAMES: tuple[str, ...] = (
    "amount_log",
    "currency_risk",
    "velocity_1h",
    "velocity_24h",
    "velocity_7d",
    "hour_sin",
    "hour_cos",
    "new_counterparty",
)

FEATURE_DIM: int = len(FEATURE_NAMES)

VELOCITY_WINDOWS: tuple[tuple[str, float], ...] = (
    ("velocity_1h", 3600.0),
    ("velocity_24h", 86400.0),
    ("velocity_7d", 604800.0),
)

MAJOR_CURRENCIES: frozenset[str] = frozenset(
    {
        "USD",
        "EUR",
        "GBP",
        "JPY",
        "CAD",
        "AUD",
        "CHF",
        "CNY",
        "HKD",
        "SGD",
        "NZD",
        "SEK",
        "NOK",
        "DKK",
        "PLN",
    }
)

HIGH_RISK_CURRENCIES: frozenset[str] = frozenset(
    {"BTC", "ETH", "USDT", "USDC", "XRP", "SOL", "LTC"}
)


def currency_risk(currency: str | None) -> float:
    """Return a deterministic risk weight in ``[0, 1]`` for a currency code.

    Major fiat currencies map to ``0.0``, known crypto assets to ``0.8``, and
    every other or missing code to ``0.5``.
    """
    code = (currency or "").upper()
    if code in MAJOR_CURRENCIES:
        return 0.0
    if code in HIGH_RISK_CURRENCIES:
        return 0.8
    return 0.5


@dataclass(frozen=True)
class TransactionFeatures:
    """Numeric feature snapshot extracted from a single transaction."""

    amount_log: float
    currency_risk: float
    velocity_1h: float
    velocity_24h: float
    velocity_7d: float
    hour_sin: float
    hour_cos: float
    new_counterparty: float
    hour_of_day: int
    currency: str

    def as_vector(self) -> list[float]:
        """Return the model input vector in :data:`FEATURE_NAMES` order."""
        return [float(getattr(self, name)) for name in FEATURE_NAMES]

    def as_dict(self) -> dict[str, float | str | int]:
        """Return a JSON-serializable audit snapshot of the features."""
        snapshot: dict[str, float | str | int] = {
            name: float(getattr(self, name)) for name in FEATURE_NAMES
        }
        snapshot["hour_of_day"] = self.hour_of_day
        snapshot["currency"] = self.currency
        return snapshot


class VelocityTracker:
    """Thread-safe in-memory account history for velocity and counterparties.

    History is intentionally simple and process-local: the risk service is a
    stateless replica fronted by the ledger, so ephemeral velocity state is a
    best-effort enrichment signal rather than a system of record.
    """

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._events: dict[str, list[tuple[datetime, str | None]]] = {}
        self._counterparties: dict[str, set[str]] = {}

    def record(
        self,
        account_id: str,
        timestamp: datetime,
        counterparty_id: str | None = None,
    ) -> None:
        """Append an observed transaction and remember its counterparty."""
        with self._lock:
            events = self._events.setdefault(account_id, [])
            events.append((timestamp, counterparty_id))
            if counterparty_id:
                self._counterparties.setdefault(account_id, set()).add(counterparty_id)

    def counts(self, account_id: str, when: datetime) -> dict[str, float]:
        """Count prior account events inside each velocity window ending at ``when``."""
        with self._lock:
            events = list(self._events.get(account_id, ()))
        result: dict[str, float] = {}
        for name, seconds in VELOCITY_WINDOWS:
            lower = when.timestamp() - seconds
            upper = when.timestamp()
            result[name] = float(
                sum(1 for event_ts, _ in events if lower <= event_ts.timestamp() <= upper)
            )
        return result

    def is_new_counterparty(self, account_id: str, counterparty_id: str | None) -> bool:
        """Return ``True`` when the counterparty has not been seen for the account."""
        if not counterparty_id:
            return False
        with self._lock:
            return counterparty_id not in self._counterparties.get(account_id, set())

    def observe_counterparty(self, account_id: str, counterparty_id: str | None) -> None:
        """Record a counterparty for an account without adding a velocity event."""
        if not counterparty_id:
            return
        with self._lock:
            self._counterparties.setdefault(account_id, set()).add(counterparty_id)

    def reset(self) -> None:
        """Clear all tracked velocity and counterparty history."""
        with self._lock:
            self._events.clear()
            self._counterparties.clear()


def _parse_timestamp(value: Any, now: datetime | None) -> datetime:
    """Coerce a timestamp field into a timezone-aware UTC datetime."""
    if value is None:
        fallback = now or datetime.now(UTC)
        return _ensure_utc(fallback)
    if isinstance(value, datetime):
        return _ensure_utc(value)
    if isinstance(value, (int, float)):
        return datetime.fromtimestamp(float(value), tz=UTC)
    if isinstance(value, str):
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
        return _ensure_utc(parsed)
    raise ValueError(f"unsupported timestamp value: {value!r}")


def _ensure_utc(value: datetime) -> datetime:
    """Attach UTC to naive datetimes and convert aware datetimes to UTC."""
    if value.tzinfo is None:
        return value.replace(tzinfo=UTC)
    return value.astimezone(UTC)


def _extract_money(transaction: Mapping[str, Any]) -> tuple[int, str]:
    """Read ``(amount_minor, currency)`` from flat or nested transaction shapes."""
    amount_field = transaction.get("amount")
    nested: Mapping[str, Any] = amount_field if isinstance(amount_field, Mapping) else {}
    raw_amount = transaction.get("amount_minor", nested.get("amount_minor", amount_field))
    if raw_amount is None:
        raise ValueError("transaction is missing amount_minor")
    if isinstance(raw_amount, bool) or not isinstance(raw_amount, (int, float)):
        raise ValueError(f"invalid amount_minor: {raw_amount!r}")
    amount_minor = int(raw_amount)
    raw_currency = transaction.get("currency", nested.get("currency", ""))
    currency = str(raw_currency or "").upper()
    return amount_minor, currency


def _extract_account_id(transaction: Mapping[str, Any]) -> str:
    """Pick the primary account/wallet identifier used for velocity tracking."""
    for key in (
        "account_id",
        "source_account_id",
        "source_wallet_id",
        "destination_wallet_id",
    ):
        value = transaction.get(key)
        if value:
            return str(value)
    return str(transaction.get("account", "") or "")


def _extract_counterparty_id(transaction: Mapping[str, Any]) -> str | None:
    """Pick the counterparty identifier used for the new-counterparty flag."""
    for key in (
        "counterparty_id",
        "counterparty",
        "destination_wallet_id",
        "destination_account_id",
        "source_wallet_id",
        "source_reference",
    ):
        value = transaction.get(key)
        if value:
            return str(value)
    return None


def _extract_timestamp(transaction: Mapping[str, Any], now: datetime | None) -> datetime:
    """Resolve the business timestamp of a transaction."""
    for key in ("timestamp", "occurred_at", "created_at"):
        if key in transaction and transaction[key] is not None:
            return _parse_timestamp(transaction[key], now)
    return _parse_timestamp(None, now)


def _apply_overrides(
    transaction: Mapping[str, Any], values: dict[str, float]
) -> dict[str, float]:
    """Apply optional caller-provided numeric feature overrides from ``features``."""
    raw = transaction.get("features")
    if not isinstance(raw, Mapping):
        return values
    for name in FEATURE_NAMES:
        if name in raw:
            try:
                values[name] = float(raw[name])
            except (TypeError, ValueError) as exc:
                raise ValueError(f"invalid override for feature {name!r}") from exc
    return values


def extract_features(
    transaction: Mapping[str, Any],
    *,
    tracker: VelocityTracker | None = None,
    now: datetime | None = None,
    record: bool = True,
) -> TransactionFeatures:
    """Extract the fixed numeric feature snapshot for ``transaction``.

    Args:
        transaction: Plain transaction dict. Supports flat keys
            (``amount_minor``, ``currency``, ``account_id``, ``timestamp``) or
            the nested ``amount = {"amount_minor": ..., "currency": ...}``
            shape used by the protobuf/HTTP contracts.
        tracker: Shared velocity history. If omitted, an ephemeral tracker is
            used so the call is side-effect free.
        now: Fallback clock when the transaction has no timestamp.
        record: When ``True``, record this transaction in ``tracker`` after
            computing its features so future calls observe the velocity.

    Returns:
        A :class:`TransactionFeatures` snapshot.

    Raises:
        ValueError: If the amount or timestamp is missing or malformed.
    """
    state = tracker if tracker is not None else VelocityTracker()
    amount_minor, currency = _extract_money(transaction)
    timestamp = _extract_timestamp(transaction, now)
    account_id = _extract_account_id(transaction)
    counterparty_id = _extract_counterparty_id(transaction)

    counts = state.counts(account_id, timestamp)
    new_counterparty = 1.0 if state.is_new_counterparty(account_id, counterparty_id) else 0.0
    hour_of_day = timestamp.hour
    fraction = timestamp.hour + timestamp.minute / 60.0 + timestamp.second / 3600.0
    angle = 2.0 * math.pi * fraction / 24.0

    values: dict[str, float] = {
        "amount_log": math.log1p(abs(float(amount_minor))),
        "currency_risk": currency_risk(currency),
        "velocity_1h": counts["velocity_1h"],
        "velocity_24h": counts["velocity_24h"],
        "velocity_7d": counts["velocity_7d"],
        "hour_sin": math.sin(angle),
        "hour_cos": math.cos(angle),
        "new_counterparty": new_counterparty,
    }
    values = _apply_overrides(transaction, values)

    if record:
        state.record(account_id, timestamp, counterparty_id)
        state.observe_counterparty(account_id, counterparty_id)

    return TransactionFeatures(
        amount_log=values["amount_log"],
        currency_risk=values["currency_risk"],
        velocity_1h=values["velocity_1h"],
        velocity_24h=values["velocity_24h"],
        velocity_7d=values["velocity_7d"],
        hour_sin=values["hour_sin"],
        hour_cos=values["hour_cos"],
        new_counterparty=values["new_counterparty"],
        hour_of_day=hour_of_day,
        currency=currency,
    )
