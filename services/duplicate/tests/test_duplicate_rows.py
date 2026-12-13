import importlib.util
import pathlib
import unittest

_MODULE_PATH = pathlib.Path(__file__).resolve().parents[1] / "services" / "duplicate_rows.py"
_SPEC = importlib.util.spec_from_file_location("duplicate_rows", _MODULE_PATH)
assert _SPEC is not None and _SPEC.loader is not None
duplicate_rows = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(duplicate_rows)


class TestDuplicateRows(unittest.TestCase):
    def test_normalize_orders_pages_clamps_and_deduplicates(self) -> None:
        rows = duplicate_rows.normalize_duplicate_pairs(
            7,
            [
                {"pagina1": 5, "pagina2": 2, "similitud": 0.961234},
                {"pagina1": 2, "pagina2": 5, "similitud": 0.985},
                {"pagina1": 3, "pagina2": 3, "similitud": 1.0},
                {"pagina1": 1, "pagina2": 4, "similitud": 99.123},
            ],
        )
        self.assertEqual(
            rows,
            [
                {"result_file_id": 7, "pagina1": 1, "pagina2": 4, "similitud": 0.99123},
                {"result_file_id": 7, "pagina1": 2, "pagina2": 5, "similitud": 0.985},
            ],
        )

    def test_empty_pairs_returns_empty_list(self) -> None:
        self.assertEqual(duplicate_rows.normalize_duplicate_pairs(7, []), [])


if __name__ == "__main__":
    unittest.main()
