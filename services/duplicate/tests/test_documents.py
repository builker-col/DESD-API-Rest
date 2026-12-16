import importlib.util
import pathlib
import tempfile
import unittest

_MODULE_PATH = pathlib.Path(__file__).resolve().parents[1] / "services" / "documents.py"
_SPEC = importlib.util.spec_from_file_location("duplicate_documents", _MODULE_PATH)
assert _SPEC is not None and _SPEC.loader is not None
documents = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(documents)


class TestListDocuments(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = pathlib.Path(self.tmp.name)

    def _make(self, relative: str) -> str:
        path = self.root / relative
        path.mkdir(parents=True)
        return str(path)

    def test_same_name_stays_separate_in_id_order(self) -> None:
        second = self._make("10/factura.pdf")
        first = self._make("9/factura.pdf")
        self.assertEqual(
            documents.list_documents(str(self.root)),
            [(first, "factura.pdf", 9), (second, "factura.pdf", 10)],
        )

    def test_old_layout_has_no_id(self) -> None:
        old = self._make("factura.pdf")
        (self.root / ".ingesting").write_text("1")
        self.assertEqual(documents.list_documents(str(self.root)), [(old, "factura.pdf", None)])


if __name__ == "__main__":
    unittest.main()
