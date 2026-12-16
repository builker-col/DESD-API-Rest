import importlib.util
import pathlib
import unittest

_MODULE_PATH = pathlib.Path(__file__).resolve().parents[1] / "services" / "deleted_tasks.py"
_SPEC = importlib.util.spec_from_file_location("duplicate_deleted_tasks", _MODULE_PATH)
assert _SPEC is not None and _SPEC.loader is not None
deleted_tasks = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(deleted_tasks)


class TestDuplicateDeletedTaskCache(unittest.TestCase):
    def test_tracks_and_evicts_oldest_entries(self) -> None:
        cache = deleted_tasks.DeletedTaskCache(max_size=2)
        cache.add("t1")
        cache.add("t2")
        cache.add("t3")
        self.assertFalse(cache.contains("t1"))
        self.assertTrue(cache.contains("t2"))
        self.assertTrue(cache.contains("t3"))


if __name__ == "__main__":
    unittest.main()
