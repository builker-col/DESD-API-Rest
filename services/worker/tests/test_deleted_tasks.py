import importlib.util
import pathlib
import unittest

_MODULE_PATH = pathlib.Path(__file__).resolve().parents[1] / "services" / "deleted_tasks.py"
_SPEC = importlib.util.spec_from_file_location("worker_deleted_tasks", _MODULE_PATH)
assert _SPEC is not None and _SPEC.loader is not None
deleted_tasks = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(deleted_tasks)


class TestDeletedTaskCache(unittest.TestCase):
    def test_tracks_and_evicts_oldest_entries(self) -> None:
        cache = deleted_tasks.DeletedTaskCache(max_size=2)
        self.assertFalse(cache.contains(""))
        self.assertFalse(cache.contains("t1"))

        cache.add("t1")
        cache.add("t2")
        self.assertTrue(cache.contains("t1"))  # refresca t1 como el más reciente
        cache.add("t3")

        self.assertTrue(cache.contains("t1"))
        self.assertFalse(cache.contains("t2"))
        self.assertTrue(cache.contains("t3"))

    def test_ignores_empty_task_id(self) -> None:
        cache = deleted_tasks.DeletedTaskCache(max_size=4)
        cache.add("")
        self.assertFalse(cache.contains(""))


if __name__ == "__main__":
    unittest.main()
