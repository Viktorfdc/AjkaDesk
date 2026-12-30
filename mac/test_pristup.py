import base64, json, os, subprocess, sys, tempfile, unittest
from unittest import mock
from pathlib import Path
sys.path[:0] = [str(Path(__file__).parent), str(Path(__file__).parent.parent / "helpdesk")]
import podpis as P, pristup as R, ajkadesk as A

A1, B1, C1 = "a" * 32, "b" * 32, "c" * 32


class Skuska(unittest.TestCase):
    def setUp(self):
        t = tempfile.TemporaryDirectory(); self.addCleanup(t.cleanup); self.d = Path(t.name)
        subprocess.run(["openssl", "genrsa", "-out", self.d / "ajkadesk-hlavny.key", "3072"], check=True, capture_output=True)
        subprocess.run(["openssl", "rsa", "-in", self.d / "ajkadesk-hlavny.key", "-pubout", "-out", self.d / "ajkadesk-hlavny.pem"], check=True, capture_output=True)
        (self.d / "posli.sh").write_text('cp "$1" "%s/prislo"; echo x >> "%s/volania"; [ -e "%s/siet" ]\n' % ((self.d,) * 3)); (self.d / "siet").touch(); (self.d / "icloud").mkdir()

    def beh(self, *odpovede, arg=()):
        o = iter(odpovede)
        with mock.patch.multiple(P, D=self.d, BALIKY=self.d / "b", POSLI=self.d / "posli.sh"), mock.patch.object(R, "ICLOUD", self.d / "icloud"), mock.patch.object(sys, "argv", ["pristup.py", *arg]), mock.patch("builtins.input", lambda *_: next(o)):
            R.main()
        b = (self.d / "prislo").read_bytes(); self.assertTrue(b.startswith(R.HLAVA) and len(b) < 20000)
        p, _, m = b[len(R.HLAVA):].partition(b"\n")
        _, n, e = A.nacitaj_kluc((self.d / "ajkadesk-hlavny.pem").read_text())
        self.assertTrue(A.podpis_ok(R.KONTEXT + m, base64.b64decode(p), n, e)); self.assertFalse(A.podpis_ok(P.KONTEXT + m, base64.b64decode(p), n, e))
        return json.loads(m)

    def test_cely(self):
        a = self.beh("FDC-PRISTUP PC-001:%s:0 AMB-002:%s:1" % (A1, B1), "ano")
        self.assertEqual(a["pocitace"], {R.odtlacok(A1): 0, R.odtlacok(B1): 1}); self.assertEqual(a["do"] - a["cislo"], R.PLATI)
        b = self.beh("", "ano"); self.assertGreater(b["cislo"], a["cislo"]); self.assertEqual(b["pocitace"], a["pocitace"])
        c = self.beh("ano", arg=["--zakaz", "pc-001"]); self.assertEqual(c["pocitace"][R.odtlacok(A1)], 2)
        d = self.beh("FDC-PRISTUP AMB-002:%s:1" % C1, "ano")      # preinštalovaný: staré id sa zakáže, skorší zákaz ostáva
        self.assertEqual(d["pocitace"], {R.odtlacok(A1): 2, R.odtlacok(B1): 2, R.odtlacok(C1): 1})

    def test_nesuhlas_a_zly_riadok(self):
        for o in (["FDC-PRISTUP PC-001:%s:0" % A1, "nie"], [""], ["rm -rf /"], ["FDC-PRISTUP PC-001:%s" % A1], ["FDC-PRISTUP PC-001:%s:2" % A1], ["FDC-PRISTUP X;y:%s:0" % A1]):
            with self.assertRaises(P.Zle): self.beh(*o)
        self.assertFalse((self.d / "prislo").exists() or (self.d / "pristup-povolenia.json").exists())

    def test_vystrahy(self):
        s = {A1: {"kod": "AMB-001", "rezim": 1}, C1: {"kod": "OLD-001", "rezim": 2}}
        self.assertIn("NEPÝTALO", R.zmeny(s, {A1: {"kod": "AMB-001", "rezim": 0}})[0])
        self.assertIn("INÝ počítač", R.zmeny(s, {B1: {"kod": "AMB-001", "rezim": 1}})[0])
        self.assertIn("Doteraz mal kód", R.zmeny(s, {A1: {"kod": "PC-001", "rezim": 1}})[0])
        self.assertIn("zakázal", R.zmeny(s, {C1: {"kod": "OLD-001", "rezim": 0}})[0])
        self.assertNotIn("⚠️", R.zmeny(s, {B1: {"kod": "NEW-001", "rezim": 0}})[0])

    def test_vypadok_siete(self):
        (self.d / "siet").unlink()
        with self.assertRaises(P.Zle): self.beh("FDC-PRISTUP PC-001:%s:0" % A1, "ano")
        (self.d / "siet").touch(); a = (self.d / "prislo").read_bytes(); self.beh(arg=["--posli"]); self.assertEqual((self.d / "prislo").read_bytes(), a)

    def test_dva_macy(self):
        a = self.beh("FDC-PRISTUP PC-001:%s:1" % A1, "ano"); (self.d / "pristup-povolenia.json").unlink()      # druhý Mac, zoznam má iba z iCloudu
        b = self.beh("FDC-PRISTUP PC-002:%s:0" % B1, "ano"); self.assertEqual(b["pocitace"], {R.odtlacok(A1): 1, R.odtlacok(B1): 0}); self.assertGreater(b["cislo"], a["cislo"])
        (self.d / "pristup-povolenia.json").write_text('{"cislo": 5, "pocitace": {}}')                      # starý zoznam na prvom Macu nevyhrá
        self.assertEqual(self.beh("", "ano")["pocitace"], b["pocitace"])
        (self.d / "icloud/FDC/.pristup-povolenia.json.icloud").touch()
        with self.assertRaises(P.Zle): self.beh("", "ano")

    def test_prijme_strazca(self):
        m = self.beh("FDC-PRISTUP PC-001:%s:1" % ("ab" * 16), "ano")
        self.assertEqual(list(m["pocitace"]), ["" .join(R.odtlacok("ab" * 16))])


if __name__ == "__main__":
    unittest.main()
