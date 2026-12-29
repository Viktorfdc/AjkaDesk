import datetime as dt, sys, unittest
from pathlib import Path
sys.path.insert(0, str(Path(__file__).parent))
import vyber as V

T = dt.datetime(2027, 1, 10, tzinfo=dt.timezone.utc)
x = lambda t, d, **k: dict({"tag_name": t, "published_at": "2027-01-%02dT00:00:00Z" % d, "draft": False, "prerelease": False}, **k)


class Skuska(unittest.TestCase):
    def test(self):
        n = {"cakat_dni": 3, "revizia": 2}
        v = [x("1.6.0", 9), x("1.5.10", 5), x("1.5.9", 2), x("nightly", 1), x("1.7.0", 1, prerelease=True)]
        self.assertEqual(V.vyber(v, set(), n, T), ("1.5.10", "1.5.10-2", True))
        self.assertEqual(V.vyber(v, {"v1.5.10-2"}, n, T)[2], False)
        self.assertEqual(V.vyber(v, set(), n, T, "1.5.9")[0], "1.5.9")
        self.assertIsNone(V.vyber(v, set(), n, T, "9.9.9"))


unittest.main() if __name__ == "__main__" else None
