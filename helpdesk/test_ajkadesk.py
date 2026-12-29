import hashlib, io, json, subprocess, tempfile, unittest
from pathlib import Path
import ajkadesk as A


def kluc(d, n):
    s = Path(d) / n
    subprocess.run(["openssl", "genrsa", "-out", str(s), "3072"], check=True, capture_output=True)
    return s, subprocess.run(["openssl", "pkey", "-in", str(s), "-pubout"], check=True, capture_output=True, text=True).stdout


def podpis(s, m):
    return subprocess.run(["openssl", "dgst", "-sha256", "-sign", str(s)], input=A.KONTEXT + m, check=True, capture_output=True).stdout


def manifest(v, **k):
    x = lambda b: hashlib.sha256(b).hexdigest()
    return json.dumps(dict({"schema": 1, "verzia": v, "commit": "c", "povod": A.ZDROJ + "v%s/" % v, "msi": {"meno": "AjkaDesk-%s-x86_64.msi" % v, "velkost": 3, "sha256": x(b"msi")},
                            "strazca": {"meno": "AjkaDesk-strazca.exe", "velkost": 3, "sha256": x(b"exe")}}, **k)).encode()


class Skuska(unittest.TestCase):
    @classmethod
    def setUpClass(c):
        c.td = tempfile.TemporaryDirectory()
        c.s, c.v = kluc(c.td.name, "a")
        c.s2, c.v2 = kluc(c.td.name, "b")

    @classmethod
    def tearDownClass(c):
        c.td.cleanup()

    def setUp(self):
        self.t, self.von = 1_800_000_000, []
        self.pc = [{"id": "%032x" % i, "kod": "K-%03d" % i, "nazov": "Firma", "kluc": "%064x" % (i + 7), "server": i % 10 == 9} for i in range(60)]
        self.d = tempfile.TemporaryDirectory()
        self.addCleanup(self.d.cleanup)
        self.a = A.AjkaDesk(self.d.name, [self.v, self.v2], lambda: self.pc, lambda t, b: self.von.append((t, b)), lambda: self.t)
        self.addCleanup(self.a.db.close)
        self.ma, self.zla, self.vyp = {}, set(), set()

    def vydaj(self, v, **k):
        m = manifest(v, **k)
        self.a.prijmi_vydanie(m, podpis(self.s, m))
        self.a.stiahni(lambda u, timeout: io.BytesIO(b"msi" if u.endswith("msi") else b"exe"))

    def pytaj(self, p, h, **k):
        telo, cas, kl = json.dumps(h).encode(), str(int(self.t)), A.odvod(p["kluc"])
        pod = A.mac(kl, "plan|%s|%s|%s" % (p["id"], cas, hashlib.sha256(telo).hexdigest()))
        kod, von, pp = self.a.odpoved(p["id"], cas, k.get("podpis", pod), telo)
        if kod == 200:
            self.assertEqual(pp, A.mac(kl, "odpoved|%s|%s" % (pod, hashlib.sha256(von).hexdigest())))
            return json.loads(von)
        return kod

    def hodina(self, n=1):
        for _ in range(n):
            self.t += 3600
            for p in self.pc:
                if p["id"] in self.vyp:
                    continue
                h = {"verzia": self.ma.get(p["id"], ""), "vysledok": "ok", "rustdesk": "nas"}
                r = self.pytaj(p, h)
                if r["manifest"]:
                    v = json.loads(A.base64.b64decode(r["manifest"]))["verzia"]
                    if (p["id"], v) in self.zla:
                        self.pytaj(p, dict(h, vysledok="vratene", zla=v, text="služba nebeží"))
                    elif self.ma.get(p["id"]) != v:
                        self.ma[p["id"]] = v
                        self.pytaj(p, dict(h, verzia=v, vysledok="aktualizovane"))
            self.a.tik()

    def povol_servery(self):
        for p in self.pc:
            if p["server"]: self.a.prikaz("server", p["kod"])

    def test_server_a_zakaz(self):
        self.a.kv("zakaznici", "ano")
        for p in self.pc[2:5]: p["zakaz"] = True
        self.a.prikaz("skusobny", "K-003")
        self.assertEqual(self.a.kv("skusobny"), "")
        self.a.prikaz("skusobny", "K-001")
        self.a.prikaz("server", "K-009")
        self.a.prikaz("server", "K-001")
        self.vydaj("1.5.5-1")
        self.hodina(24 * 9)
        self.assertEqual(self.a.aktualna()["stav"], "hotova")
        self.hodina(5)
        self.assertEqual({p["kod"] for p in self.pc if p["id"] not in self.ma}, {"K-002", "K-003", "K-004", "K-019", "K-029", "K-039", "K-049", "K-059"})

    def pocet(self, v):
        return sum(x == v for x in self.ma.values())

    def test_postupne(self):
        self.a.prikaz("skusobny", "k-001")
        self.vydaj("1.5.5-1")
        self.hodina(11)
        self.assertEqual(self.pocet("1.5.5-1"), 1)
        self.hodina(60)
        self.assertEqual(self.pocet("1.5.5-1"), 1)          # bez súhlasu ďalej nejde
        self.assertEqual(sum("zákazníkov" in t for t, _ in self.von), 1)
        self.a.prikaz("povol")
        self.povol_servery()
        self.hodina(2)
        self.assertEqual(self.pocet("1.5.5-1"), 4)
        self.hodina(25)
        self.assertEqual(self.pocet("1.5.5-1"), 7)
        self.assertFalse(any(p["server"] and p["id"] in self.ma for p in self.pc))
        self.hodina(30)
        self.assertEqual(self.pocet("1.5.5-1"), 60)
        self.assertIn("na 60 z 60", self.von[-1][0])
        n = len(self.von)                                    # druhá verzia ide sama
        self.vydaj("1.5.6-1")
        self.hodina(80)
        self.assertEqual(self.pocet("1.5.6-1"), 60)
        self.assertEqual(len(self.von) - n, 4)

    def test_chyba_zastavi(self):
        self.a.prikaz("skusobny", "K-001")
        self.zla.add((self.pc[1]["id"], "1.5.5-1"))
        self.vydaj("1.5.5-1")
        self.hodina(100)
        self.assertEqual(self.pocet("1.5.5-1"), 0)
        self.assertEqual(sum("zastavil" in t for t, _ in self.von), 1)
        self.vydaj("1.5.5-2")                                # opravená verzia ide od začiatku
        self.hodina(1)
        self.assertEqual(self.pocet("1.5.5-2"), 1)

    def test_navrat_a_zastavenie(self):
        self.a.kv("zakaznici", "ano")
        self.a.prikaz("skusobny", "K-001")
        self.vydaj("1.5.5-1")
        self.hodina(100)
        self.vydaj("1.5.6-1")
        self.hodina(14)
        self.a.prikaz("zastav")
        n = self.pocet("1.5.6-1")
        self.hodina(100)
        self.assertEqual(self.pocet("1.5.6-1"), n)
        self.a.prikaz("navrat")
        r = self.pytaj(self.pc[1], {"verzia": "1.5.6-1", "vysledok": "ok"})
        self.assertEqual((r["navrat_z"], r["manifest"]), ("1.5.6-1", ""))

    def test_zastavenie_plati_na_vsetko(self):
        self.a.kv("zakaznici", "ano")
        self.a.prikaz("skusobny", "K-001")
        self.vydaj("1.5.5-1")
        self.hodina(66)
        self.assertEqual(self.a.aktualna()["stav"], "hotova")
        self.vydaj("1.5.6-1")
        novy = dict(self.pc[0], id="f" * 32, kod="K-900")
        self.pc.append(novy)
        self.a.prikaz("zastav:1.5.6-1")
        q = lambda: self.pytaj(novy, {"rustdesk": "nas"})["manifest"]
        self.assertEqual(q(), "")                            # ani staršia hotová verzia
        self.a.prikaz("pokracuj:1.5.6-1")
        self.assertNotEqual(self.pytaj(self.pc[1], {"verzia": "1.5.5-1"})["manifest"], "")
        self.a.prikaz("zastav")
        self.vydaj("1.5.7-1")                                # nový podpis zastavenie ruší
        self.assertNotEqual(self.pytaj(self.pc[1], {"verzia": "1.5.5-1"})["manifest"], "")

    def test_vypnuta_sluzba_caka_na_povolenie(self):
        self.a.kv("zakaznici", "ano")
        self.a.prikaz("skusobny", "K-001")
        self.vydaj("1.5.5-1")
        p, h = self.pc[1], {"rustdesk": "nas", "vysledok": "vypnuta", "text": "Službu RustDesk vypol používateľ."}
        self.von.clear()
        for _ in range(3):
            self.assertFalse(self.pytaj(p, h)["zapni"])
        self.assertEqual([(len(x[0]) > 0, [t for _, t in x[1]]) for x in self.von], [(True, ["zapni K-001:1.5.5-1"])])   # iba jedna správa
        self.a.prikaz("zapni K-001:1.5.5-1")
        o = self.pytaj(p, h)
        self.assertTrue(o["zapni"] and o["manifest"])
        self.pytaj(p, {"verzia": "1.5.5-1", "vysledok": "aktualizovane"})
        self.assertFalse(self.pytaj(p, dict(h, verzia="1.5.5-1"))["zapni"])                                              # nabudúce sa pýta znova

    def test_vypnuta_sluzba_nezdrzi_ostatnych(self):
        self.a.kv("zakaznici", "ano")
        self.a.prikaz("skusobny", "K-001")
        self.vydaj("1.5.5-1")
        for p in self.pc[2:12]:
            self.pytaj(p, {"rustdesk": "nas", "vysledok": "vypnuta"})
        r = dict(self.a.aktualna(), kruh=3)
        self.assertFalse({p["id"] for p in self.pc[2:12]} & self.a.kruh(r))

    def test_stare_tlacidlo_iba_zastavi(self):
        self.a.prikaz("skusobny", "K-001")
        self.vydaj("1.5.5-1")
        self.assertEqual([p for _, p in self.von[-1][1]], ["zastav:1.5.5-1"])
        self.vydaj("1.5.6-1")
        for co in ("povol", "pokracuj", "dalej"):
            self.a.prikaz(co + ":1.5.5-1")
            self.assertEqual((self.a.kv("stop"), self.a.aktualna()["kruh"]), ("", 0))
        self.a.prikaz("navrat:1.5.5-1")
        self.assertEqual((self.a.kv("stop"), self.a.kv("navrat_z")), ("ano", ""))

    def test_vypnuty_pocitac_nezdrzi_ostatnych(self):
        self.a.kv("zakaznici", "ano")
        self.a.prikaz("skusobny", "K-001")
        self.hodina(1)
        self.vydaj("1.5.5-1")
        self.hodina(1)
        r = self.a.q("SELECT * FROM verzie").fetchone()
        self.vyp = {p["id"] for p in self.pc[40:]} - self.a.kruh(dict(r, kruh=2))
        self.povol_servery()
        self.hodina(24 * 11)
        self.assertEqual(self.a.aktualna()["stav"], "hotova")
        self.assertIn("po zapnutí", self.von[-1][0])
        self.vyp = set()
        self.hodina(2)
        self.assertEqual(self.pocet("1.5.5-1"), 60)

    def test_podpis(self):
        m = manifest("1.5.5-1")
        p = podpis(self.s, m)
        with self.assertRaises(A.Zla): self.a.prijmi_vydanie(m + b" ", p)
        with self.assertRaises(A.Zla): self.a.prijmi_vydanie(m, p[:-1] + bytes([p[-1] ^ 1]))
        cudzi, _ = kluc(self.d.name, "x")
        with self.assertRaises(A.Zla): self.a.prijmi_vydanie(m, podpis(cudzi, m))
        self.vydaj("1.5.6-1")
        with self.assertRaises(A.Zla): self.a.prijmi_vydanie(m, p)       # staršia
        o1 = A.nacitaj_kluc(self.v)[0]
        n = manifest("1.5.7-1", zrus_kluce=[o1])
        self.a.prijmi_vydanie(n, podpis(self.s2, n))         # záložný kľúč zruší hlavný
        z = manifest("1.5.8-1")
        with self.assertRaises(A.Zla): self.a.prijmi_vydanie(z, podpis(self.s, z))

    def test_zly_subor(self):
        m = manifest("1.5.5-1")
        self.a.prijmi_vydanie(m, podpis(self.s, m))
        with self.assertRaises(A.Zla): self.a.stiahni(lambda u, timeout: io.BytesIO(b"zle"))
        self.assertIsNone(self.a.aktualna())
        self.assertIsNone(self.a.subor("../../etc/passwd"))

    def test_cudzi_a_opakovany(self):
        p = self.pc[0]
        self.assertEqual(self.pytaj(p, {}, podpis="0" * 64), 404)
        self.pytaj(p, {})
        self.t -= 100
        self.assertEqual(self.pytaj(p, {}), 403)

    def test_vymena_kluca(self):
        stary = dict(self.pc[0])
        self.assertIsInstance(self.pytaj(stary, {}), dict)
        self.pc[0].update(kluc="ab" * 32, kluc_stary=stary["kluc"])
        self.t += 1
        self.assertIsInstance(self.pytaj(stary, {}), dict)
        self.assertIsInstance(self.pytaj(self.pc[0], {}), dict)
        self.assertEqual(self.pytaj(stary, {}), 404)

    def test_strazi(self):
        self.a.strazi("1.6.0", self.t - 5 * 86400)
        self.assertEqual(self.von, [])
        for _ in range(3): self.a.strazi("1.6.0", self.t - 11 * 86400)
        self.assertEqual(len(self.von), 1)


if __name__ == "__main__":
    unittest.main()
