import importlib.util
import pathlib
import unittest

_MODULE_PATH = pathlib.Path(__file__).resolve().parents[1] / "services" / "db_retry.py"
_SPEC = importlib.util.spec_from_file_location("duplicate_db_retry", _MODULE_PATH)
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


class TestDuplicateDbRetry(unittest.TestCase):
    def test_retries_sqlserver_deadlock_and_succeeds(self) -> None:
        calls = 0
        sleeps: list[float] = []

        def op() -> str:
            nonlocal calls
            calls += 1
            if calls == 1:
                raise _FakeDBAPIError(_FakeOrigError("40001", "deadlocked (1205)"))
            return "saved"

        self.assertEqual(
            db_retry.run_with_deadlock_retry(op, max_attempts=3, sleep=sleeps.append),
            "saved",
        )
        self.assertEqual(calls, 2)
        self.assertEqual(len(sleeps), 1)

    def test_ignores_non_deadlock_error(self) -> None:
        calls = 0

        def op() -> None:
            nonlocal calls
            calls += 1
            raise RuntimeError("boom")

        with self.assertRaises(RuntimeError):
            db_retry.run_with_deadlock_retry(op, max_attempts=3, sleep=lambda _: None)
        self.assertEqual(calls, 1)


if __name__ == "__main__":
    unittest.main()
