import importlib.util
import pathlib
import unittest

_MODULE_PATH = pathlib.Path(__file__).resolve().parents[1] / "services" / "page_row.py"
_SPEC = importlib.util.spec_from_file_location("page_row", _MODULE_PATH)
assert _SPEC is not None and _SPEC.loader is not None
page_row = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(page_row)


class TestPageRow(unittest.TestCase):
    def test_build_result_page_row_maps_all_models(self) -> None:
        row = page_row.build_result_page_row(
            42,
            3,
            [
                {"modelo": "rode", "nombre_clase": "rotado", "confianza_pct": 95.236, "tiempo_inferencia": 0.1},
                {"modelo": "tilde", "nombre_clase": "no inclinado", "confianza_pct": 81.5, "tiempo_inferencia": 0.05},
                {"modelo": "cude", "nombre_clase": "con corte de informacion", "confianza_pct": 88.0, "tiempo_inferencia": 0.07},
                {"modelo": "legibility", "nombre_clase": "legible", "confianza_pct": 99.9, "tiempo_inferencia": 0.03},
                {"modelo": "blanco", "nombre_clase": "dudosa", "confianza_pct": 62.4, "tiempo_inferencia": 0.02},
            ],
        )
        self.assertEqual(row["result_file_id"], 42)
        self.assertEqual(row["pagina"], 3)
        self.assertTrue(row["es_rotado"])
        self.assertEqual(row["conf_rotacion"], 95.24)
        self.assertFalse(row["es_inclinado"])
        self.assertEqual(row["conf_inclinacion"], 81.5)
        self.assertTrue(row["tiene_corte"])
        self.assertEqual(row["conf_corte"], 88.0)
        self.assertFalse(row["es_ilegible"])
        self.assertEqual(row["conf_legibilidad"], 99.9)
        self.assertFalse(row["es_blanco"])
        self.assertTrue(row["es_blanco_dudoso"])
        self.assertEqual(row["conf_blanco"], 62.4)
        self.assertFalse(row["fallo"])
        self.assertEqual(row["tiempo_inferencia"], 0.27)

    def test_blank_and_doubtful_are_mutually_exclusive(self) -> None:
        row = page_row.build_result_page_row(
            10,
            1,
            [{"modelo": "blanco", "nombre_clase": "en blanco", "confianza_pct": 97.0, "tiempo_inferencia": 0.01}],
        )
        self.assertTrue(row["es_blanco"])
        self.assertFalse(row["es_blanco_dudoso"])
        self.assertIsNone(row["conf_rotacion"])

    def test_merge_result_page_rows_deduplicates_and_sorts(self) -> None:
        r1 = page_row.build_result_page_row(
            2, 5, [{"modelo": "rode", "nombre_clase": "rotado", "confianza_pct": 91.0, "tiempo_inferencia": 0.1}]
        )
        r2 = page_row.build_result_page_row(
            2, 5, [{"modelo": "cude", "nombre_clase": "con corte de informacion", "confianza_pct": 85.0, "tiempo_inferencia": 0.2}]
        )
        r3 = page_row.build_result_page_row(
            1, 1, [{"modelo": "tilde", "nombre_clase": "inclinado", "confianza_pct": 90.0, "tiempo_inferencia": 0.05}]
        )
        merged = page_row.merge_result_page_rows([r1, r2, r3])
        self.assertEqual([(r["result_file_id"], r["pagina"]) for r in merged], [(1, 1), (2, 5)])
        self.assertTrue(merged[1]["es_rotado"])
        self.assertEqual(merged[1]["conf_rotacion"], 91.0)
        self.assertTrue(merged[1]["tiene_corte"])
        self.assertEqual(merged[1]["conf_corte"], 85.0)


if __name__ == "__main__":
    unittest.main()
