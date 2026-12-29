import tempfile, unittest
from pathlib import Path
import uprav


class Skuska(unittest.TestCase):
    def test_konce_riadkov(self):
        """Git na Windowse dáva CRLF, úprava musí sedieť aj tam a konce riadkov nezmiešať."""
        with tempfile.TemporaryDirectory() as t:
            c = Path(t) / "x"
            for nl in (b"\n", b"\r\n"):
                c.write_bytes(b"a" + nl + b"b {" + nl + b"c" + nl)
                uprav.zamen(Path(t), "x", "b {\n", "b {\n  d\n")
                self.assertEqual(c.read_bytes(), nl.join([b"a", b"b {", b"  d", b"c", b""]))
            with self.assertRaises(uprav.Nesedi):
                uprav.zamen(Path(t), "x", "nie je\n", "")


if __name__ == "__main__":
    unittest.main()
