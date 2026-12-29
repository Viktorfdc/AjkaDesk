import json, os, shutil, subprocess, sys, tempfile, unittest
from unittest import mock
from pathlib import Path
sys.path[:0] = [str(Path(__file__).parent), str(Path(__file__).parent.parent / "helpdesk")]
import podpis as P, ajkadesk as A

C, R = "a" * 40, "b" * 40


class Skuska(unittest.TestCase):
    def setUp(self):
        t = tempfile.TemporaryDirectory(); self.addCleanup(t.cleanup); self.d = Path(t.name)
        self.v = "1.5.5-1"
        self.msi = "AjkaDesk-%s-x86_64.msi" % self.v
        (self.d / self.msi).write_bytes(b"msi"); (self.d / "AjkaDesk-strazca.exe").write_bytes(b"exe")
        subprocess.run([sys.executable, str(Path(__file__).parent.parent / "uprava/povod.py"), str(self.d), self.v, "1.5.5", R, C], check=True)
        # Falošný gh: uspeje, iba keď sa overuje proti commitu C. Skutočný doklad sa skúša až na prvom vydaní.
        self.gh = self.d / "gh"
        self.gh.write_text('#!/bin/bash\n[[ "$*" == *"--source-digest %s "* && "$*" == *"--deny-self-hosted-runners"* ]] || { echo zly commit >&2; exit 1; }\n' % C)
        self.gh.chmod(0o700)

    def over(self, c=C, of=R):
        return P.over_povod(self.d, self.v, c, str(self.gh), lambda t: of)

    def test_v_poriadku_a_helpdesk_prijme(self):
        p = self.over()
        k, v = self.d / "k", self.d / "v"
        subprocess.run(["openssl", "genrsa", "-out", k, "3072"], check=True, capture_output=True)
        subprocess.run(["openssl", "rsa", "-in", k, "-pubout", "-out", v], check=True, capture_output=True)
        m = P.manifest(p)
        s = P.podpis(m, k, v)
        self.assertEqual(A.over(m, s, [A.nacitaj_kluc(v.read_text())])["verzia"], self.v)
        self.assertEqual(P.der_odtlacok(v), A.nacitaj_kluc(v.read_text())[0])
        (Path(os.environ.get("KAM", self.d)) / "vzor.json").write_text(json.dumps({"m": m.decode(), "s": s.hex(), "k": v.read_text()}))

    def test_iny_commit(self):
        with self.assertRaises(P.Zle): self.over(c="c" * 40)

    def test_neoficialny_rustdesk(self):
        with self.assertRaises(P.Zle): self.over(of="d" * 40)

    def test_vymeneny_subor(self):
        (self.d / self.msi).write_bytes(b"zle")
        with self.assertRaises(P.Zle): self.over()

    def test_jeden_prikaz(self):
        """Podpis aj odoslanie naraz, po chybe siete sa iba pošle znova, potom už nič."""
        d = self.d / "FDC"; d.mkdir()
        k, v = d / "ajkadesk-hlavny.key", d / "ajkadesk-hlavny.pem"
        subprocess.run(["openssl", "genrsa", "-out", k, "3072"], check=True, capture_output=True)
        subprocess.run(["openssl", "rsa", "-in", k, "-pubout", "-out", v], check=True, capture_output=True)
        (d / "commit").write_text(C + "\n"); (self.d / "doklad.jsonl").write_text("")
        (d / "posli.sh").write_text('echo "$1" >> "%s/volania"; [ -e "%s/siet" ]\n' % (d, d))
        with mock.patch.multiple(P, D=d, SCHVALENY=d / "commit", VYDANE=d / "vydane", POSLANE=d / "poslane", BALIKY=d / "b", POSLI=d / "posli.sh",
                                 najnovsia=lambda: self.v, oficialny_commit=lambda t: R, stiahni=lambda u, kam: shutil.copy(self.d / Path(kam).name, kam)), \
             mock.patch.object(P.shutil, "which", lambda n: str(self.gh)), mock.patch.object(sys, "argv", ["podpis.py"]):
            with self.assertRaises(P.Zle): P.main()
            b = d / "b" / "AjkaDesk-1.5.5-1.ajkadesk"
            obsah = b.read_bytes()
            self.assertTrue(obsah.startswith(b"FDCAJKADESK1\n") and len(obsah) <= 20000)
            (d / "siet").touch()
            P.main(); P.main()
            self.assertEqual((d / "volania").read_text().split(), [str(b)] * 2)
            self.assertEqual(b.read_bytes(), obsah)


if __name__ == "__main__":
    unittest.main()
