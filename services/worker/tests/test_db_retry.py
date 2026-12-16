import importlib.util
import pathlib
import unittest

_MODULE_PATH = pathlib.Path(__file__).resolve().parents[1] / "services" / "db_retry.py"
_SPEC = importlib.util.spec_from_file_location("worker_db_retry", _MODULE_PATH)
assert _SPEC is not None and _SPEC.loader is not None
db_retry = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(db_retry)


class _FakeOrigError(Exception):
    def __init__(self, *args, pgcode=None):
        super().__init__(*args)
        self.pgcode = pgcode


class _FakeDBAPIError(Exception):
    def __init__(self, orig):
        super().__init__(str(orig))
        self.orig = orig


class TestDbRetry(unittest.TestCase):
    def test_detects_sqlserver_deadlock_1205(self) -> None:
        orig = _FakeOrigError(
            "40001",
            "[40001] [Microsoft][ODBC Driver 18 for SQL Server][SQL Server]"
            "Transaction (Process ID 162) was deadlocked on lock resources "
            "with another process and has been chosen as the deadlock victim. (1205)",
        )
        self.assertTrue(db_retry.is_deadlock_error(_FakeDBAPIError(orig)))

    def test_detects_postgres_deadlock_40p01(self) -> None:
        orig = _FakeOrigError("deadlock detected", pgcode="40P01")
        self.assertTrue(db_retry.is_deadlock_error(_FakeDBAPIError(orig)))

    def test_ignores_non_deadlock_errors(self) -> None:
        orig = _FakeOrigError("23000", "Violation of PRIMARY KEY constraint (2627)")
        self.assertFalse(db_retry.is_deadlock_error(_FakeDBAPIError(orig)))

    def test_retries_until_success(self) -> None:
        calls = 0
        sleeps: list[float] = []

        def op() -> str:
            nonlocal calls
            calls += 1
            if calls < 3:
                raise _FakeDBAPIError(_FakeOrigError("40001", "deadlocked (1205)"))
            return "ok"

        result = db_retry.run_with_deadlock_retry(op, max_attempts=5, sleep=sleeps.append)
        self.assertEqual(result, "ok")
        self.assertEqual(calls, 3)
        self.assertEqual(len(sleeps), 2)

    def test_does_not_retry_non_deadlock_error(self) -> None:
        calls = 0
        sleeps: list[float] = []

        def op() -> None:
            nonlocal calls
            calls += 1
            raise ValueError("invalid payload")

        with self.assertRaises(ValueError):
            db_retry.run_with_deadlock_retry(op, max_attempts=5, sleep=sleeps.append)
        self.assertEqual(calls, 1)
        self.assertEqual(sleeps, [])

    def test_raises_after_exhausting_attempts(self) -> None:
        calls = 0
        sleeps: list[float] = []

        def op() -> None:
            nonlocal calls
            calls += 1
            raise _FakeDBAPIError(_FakeOrigError("40001", "deadlocked (1205)"))

        with self.assertRaises(_FakeDBAPIError):
            db_retry.run_with_deadlock_retry(op, max_attempts=3, sleep=sleeps.append)
        self.assertEqual(calls, 3)
        self.assertEqual(len(sleeps), 2)


if __name__ == "__main__":
    unittest.main()
