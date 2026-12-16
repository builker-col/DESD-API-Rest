import random
import time
from typing import Callable, TypeVar

T = TypeVar("T")

_DEADLOCK_SQLSTATES = frozenset({"40001", "40P01"})


def is_deadlock_error(exc: BaseException) -> bool:
    """Detecta errores transitorios de deadlock en SQL Server (1205/40001) y PostgreSQL (40P01)."""
    orig = getattr(exc, "orig", exc)

    pgcode = getattr(orig, "pgcode", None)
    if pgcode in _DEADLOCK_SQLSTATES:
        return True

    args = getattr(orig, "args", ())
    if args and str(args[0]) in _DEADLOCK_SQLSTATES:
        return True

    msg = str(orig).lower()
    return "deadlock" in msg or "(1205)" in msg


def run_with_deadlock_retry(
    operation: Callable[[], T],
    *,
    max_attempts: int = 5,
    base_delay_s: float = 0.05,
    max_delay_s: float = 0.5,
    sleep: Callable[[float], None] = time.sleep,
) -> T:
    """Reintenta una transacción cuando la BD la aborta como víctima de deadlock."""
    attempts = max(1, max_attempts)
    for attempt in range(1, attempts + 1):
        try:
            return operation()
        except Exception as exc:
            if attempt >= attempts or not is_deadlock_error(exc):
                raise
            delay = min(max_delay_s, base_delay_s * (2 ** (attempt - 1))) * random.uniform(0.5, 1.5)
            print(
                f"[DatabaseService] Deadlock detectado (intento {attempt}/{attempts}), "
                f"reintentando en {delay:.3f}s...",
                flush=True,
            )
            sleep(delay)
    raise AssertionError("unreachable")
