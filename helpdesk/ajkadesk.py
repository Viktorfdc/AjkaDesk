"""Rozosielanie AjkaDesku z HelpDesku: overí podpis verzie, pošle ju najprv na skúšobný počítač, potom postupne ďalším,
pri chybe zastaví a napíše. Iba štandardný Python. Súkromný podpisový kľúč tu nikdy nie je, vydať vlastnú verziu nevie.
Rozhranie je v ROZHRANIE.md, pripojenie do HelpDesku na konci toho istého súboru."""
import base64, datetime as dt, hashlib, hmac, json, os, re, sqlite3, threading, urllib.request
from pathlib import Path

KONTEXT = b"AjkaDesk manifest v1\n"
ZDROJ = "https://github.com/Viktorfdc/AjkaDesk/releases/download/"
VERZIA = re.compile(r"(\d{1,4})\.(\d{1,4})\.(\d{1,4})-(\d{1,4})")
SHA = re.compile(r"[0-9a-f]{64}")
KRUHY = ("skúšobný počítač", "tri počítače", "desatina počítačov", "všetky počítače")
CAKAJ_H = (12, 24, 24)                     # ako dlho musí kruh bežať bez chyby, kým sa pustí ďalší
ZNAMY = {"ok", "opravene", "aktualizovane", "odlozene", "stiahnutie", "vratene", "zlyhala", "navrat_zlyhal", "nebezi", "cudzi", "caka", "vypnuta", ""}
ZLE = {"vratene", "zlyhala", "navrat_zlyhal"}


class Zla(Exception):
    pass


def odvod(kluc_pc):
    """Kľúč strážcu z kľúča počítača (hex), rovnako ho počíta DesktopInfo."""
    return hmac.new(bytes.fromhex(kluc_pc), b"ajkadesk", hashlib.sha256).digest()


def mac(k, t):
    return hmac.new(k, t.encode(), hashlib.sha256).hexdigest()


def cislo(v):
    m = VERZIA.fullmatch(v or "")
    return tuple(map(int, m.groups())) if m else (-1,)


def _der(d, i):
    t, n, i = d[i], d[i + 1], i + 2
    if n & 0x80:
        k = n & 0x7F
        n, i = int.from_bytes(d[i:i + k], "big"), i + k
    if i + n > len(d):
        raise Zla("poškodený kľúč")
    return t, d[i:i + n], i + n


def nacitaj_kluc(pem):
    """Verejný kľúč RSA z PEM (SubjectPublicKeyInfo) -> (odtlačok, n, e)."""
    d = base64.b64decode("".join(x for x in pem.split("\n") if "-----" not in x))
    _, spki, _ = _der(d, 0)
    _, _, i = _der(spki, 0)
    t, bity, _ = _der(spki, i)
    _, rsa, _ = _der(bity[1:], 0)
    _, n, i = _der(rsa, 0)
    _, e, _ = _der(rsa, i)
    n, e = int.from_bytes(n, "big"), int.from_bytes(e, "big")
    if t != 3 or n.bit_length() < 3072 or e != 65537:
        raise Zla("kľúč musí byť RSA aspoň 3072")
    return hashlib.sha256(d).hexdigest(), n, e


def podpis_ok(data, podpis, n, e):
    k = (n.bit_length() + 7) // 8
    if len(podpis) != k or int.from_bytes(podpis, "big") >= n:
        return False
    t = bytes.fromhex("3031300d060960864801650304020105000420") + hashlib.sha256(data).digest()
    return hmac.compare_digest(pow(int.from_bytes(podpis, "big"), e, n).to_bytes(k, "big"), b"\0\1" + b"\xff" * (k - len(t) - 3) + b"\0" + t)


def over(manifest, podpis, kluce, zrusene=()):
    """Rovnaké pravidlá ako v strážcovi, aby HelpDesk nerozosielal niečo, čo počítače odmietnu."""
    kto = [o for o, n, e in kluce if o not in zrusene and podpis_ok(KONTEXT + manifest, podpis, n, e)]
    if not kto:
        raise Zla("podpis verzie nie je platný")
    m = json.loads(manifest)
    v = m.get("verzia", "")
    if m.get("schema") != 1 or not VERZIA.fullmatch(v):
        raise Zla("zlý manifest")
    if m["msi"]["meno"] != "AjkaDesk-%s-x86_64.msi" % v or m["strazca"]["meno"] != "AjkaDesk-strazca.exe" or m.get("povod") != ZDROJ + "v%s/" % v:
        raise Zla("zlý názov alebo adresa v manifeste")
    for x in (m["msi"], m["strazca"]):
        if not SHA.fullmatch(x["sha256"]) or type(x["velkost"]) is not int or not 0 < x["velkost"] <= 300 << 20:
            raise Zla("zlý odtlačok v manifeste")
    m["podpisal"] = kto[0]
    return m


SCHEMA = """
CREATE TABLE IF NOT EXISTS kv(k TEXT PRIMARY KEY, v TEXT);
CREATE TABLE IF NOT EXISTS verzie(verzia TEXT PRIMARY KEY, manifest BLOB, podpis BLOB, stav TEXT, kruh INTEGER, kruh_od REAL, pridane REAL);
CREATE TABLE IF NOT EXISTS pc(id TEXT PRIMARY KEY, verzia TEXT, vysledok TEXT, text TEXT, rustdesk TEXT, zla TEXT, predosla TEXT, windows TEXT, cas INTEGER, videne REAL);
CREATE TABLE IF NOT EXISTS vydane(verzia TEXT, id TEXT, kedy REAL, vysledok TEXT DEFAULT '', PRIMARY KEY(verzia,id));
"""


class AjkaDesk:
    """posli(text, tlacidla) pošle správu do FDC - HelpDesk, tlačidlá sú [(nápis, príkaz)], príkaz sa vráti do prikaz().
    pocitace() vráti [{"id","kod","nazov","kluc","server":bool,"zakaz":bool,"kluc_stary"}] aktívnych počítačov.
    kluc_stary platí pri výmene kľúča, kým sa počítač raz neozve novým.
    server: AjkaDesk dostane až po prikaz("server", KÓD). zakaz: firma s aktualizáciami nesúhlasila, nedostane ho nikdy."""

    def __init__(self, dir, kluce, pocitace, posli, teraz=lambda: dt.datetime.now().timestamp()):
        self.dir, self.pocitace, self._posli, self.teraz = Path(dir), pocitace, posli, teraz
        self.dir.mkdir(parents=True, exist_ok=True)
        self.kluce = [nacitaj_kluc(p) for p in kluce]
        self.zamok = threading.RLock()
        self.db = sqlite3.connect(self.dir / "ajkadesk.db", check_same_thread=False, isolation_level=None)
        self.db.row_factory = sqlite3.Row
        self.db.executescript(SCHEMA)

    def posli(self, text, tlacidla):
        """Každé tlačidlo nesie číslo verzie, ku ktorej správa patrí."""
        r = self.q("SELECT verzia FROM verzie WHERE stav IN ('ide','hotova','zastavena') ORDER BY pridane DESC LIMIT 1").fetchone()
        self._posli(text, [(n, "%s:%s" % (p, r["verzia"]) if r else p) for n, p in tlacidla])

    def q(self, s, *a):
        return self.db.execute(s, a)

    def kv(self, k, v=None):
        if v is not None:
            self.q("INSERT OR REPLACE INTO kv VALUES(?,?)", k, v)
            return v
        r = self.q("SELECT v FROM kv WHERE k=?", k).fetchone()
        return r["v"] if r else ""

    # ---------- nová verzia
    def prijmi_vydanie(self, manifest, podpis):
        """Podpísaný manifest z Macu. Vyhodí Zla, keď nie je v poriadku."""
        with self.zamok:
            zr = set(json.loads(self.kv("zrusene") or "[]"))
            m = over(manifest, podpis, self.kluce, zr)
            v = m["verzia"]
            if any(cislo(x["verzia"]) >= cislo(v) for x in self.q("SELECT verzia FROM verzie")):
                raise Zla("verziu %s alebo novšiu už mám" % v)
            zr |= {k for k in m.get("zrus_kluce", []) if k != m["podpisal"]}
            self.kv("zrusene", json.dumps(sorted(zr)))
            self.q("INSERT INTO verzie VALUES(?,?,?,'stahuje',0,0,?)", v, manifest, podpis, self.teraz())
            self.kv("stop", "")              # podpis novej verzie je súhlas človeka, ruší staré zastavenie aj návrat
            self.kv("navrat_z", "")
            return v

    def subor(self, sha):
        """Cesta k súboru pre GET /ad/<sha256>, iba k tým, ktoré patria k podpísanej verzii."""
        c = self.dir / ("s-" + sha)
        return c if SHA.fullmatch(sha) and c.is_file() else None

    def stiahni(self, otvor=urllib.request.urlopen):
        """Volať mimo hlavnej slučky, trvá minúty. Súbor sa uloží, iba keď sedí odtlačok z podpísaného manifestu."""
        for r in self.q("SELECT * FROM verzie WHERE stav='stahuje'").fetchall():
            m = json.loads(r["manifest"])
            for x in (m["msi"], m["strazca"]):
                c = self.dir / ("s-" + x["sha256"])
                if c.is_file():
                    continue
                t, h, n = c.with_name(c.name + ".cast"), hashlib.sha256(), 0
                with otvor(m["povod"] + x["meno"], timeout=60) as o, open(t, "wb") as f:
                    while n <= x["velkost"] and (b := o.read(1 << 20)):
                        f.write(b), h.update(b)
                        n += len(b)
                if n != x["velkost"] or h.hexdigest() != x["sha256"]:
                    t.unlink()
                    raise Zla("stiahnutý súbor %s nemá správny odtlačok" % x["meno"])
                os.replace(t, c)
            with self.zamok:
                self.q("UPDATE verzie SET stav='nahradena' WHERE stav IN ('ide','zastavena')")
                self.q("UPDATE verzie SET stav='ide', kruh=0, kruh_od=? WHERE verzia=?", self.teraz(), r["verzia"])
                p = self.meno(self.kv("skusobny"))
                if p:
                    self.posli("🧪 Nový AjkaDesk %s, podpis je v poriadku.\nNajprv ho dostane %s, potom pôjde postupne sám ďalej." % (r["verzia"], p), [("⛔ Zastaviť", "zastav")])
                else:
                    self.posli("🧪 Nový AjkaDesk %s, podpis je v poriadku.\nKtorý počítač ho má vyskúšať prvý? Napíš /ajkadesk skusobny KÓD." % r["verzia"], [])
            self.uprac()

    def uprac(self):
        nechaj = set()
        for r in self.q("SELECT manifest FROM verzie ORDER BY pridane DESC LIMIT 3"):
            m = json.loads(r["manifest"])
            nechaj |= {m["msi"]["sha256"], m["strazca"]["sha256"]}
        for c in self.dir.glob("s-*"):
            if c.name[2:] not in nechaj and not c.name.endswith(".cast"):
                c.unlink()

    def meno(self, id):
        return next(("%s · %s" % (p["kod"], p["nazov"]) for p in self.pocitace() if p["id"] == id), "")

    # ---------- počítače
    def aktualna(self):
        if self.kv("stop"):                  # Zastaviť platí na všetko, aj na staršiu hotovú verziu
            return None
        return self.q("SELECT * FROM verzie WHERE stav IN ('ide','hotova') ORDER BY pridane DESC LIMIT 1").fetchone()

    def odpoved(self, kto, cas, podpis, telo):
        """POST /ad?op=plan -> (kód, telo, podpis odpovede)."""
        p = next((x for x in self.pocitace() if x["id"] == kto), None)
        if not p or not re.fullmatch(r"\d{10}", cas or "") or len(telo) > 20000:
            return 404, b"", ""
        for kluc in filter(None, (p["kluc"], p.get("kluc_stary"))):
            k = odvod(kluc)
            if hmac.compare_digest(mac(k, "plan|%s|%s|%s" % (kto, cas, hashlib.sha256(telo).hexdigest())), podpis or ""):
                break
        else:
            return 404, b"", ""
        znacka = hashlib.sha256(odvod(p["kluc"])).hexdigest()
        if kluc != p["kluc"] and self.kv("kluc:" + kto) == znacka:
            return 404, b"", ""        # nový kľúč už počítač použil, starý neplatí
        if abs(self.teraz() - int(cas)) > 48 * 3600:
            return 403, b"", ""
        try:
            h = {a: str(b)[:300] for a, b in json.loads(telo).items()}
        except (ValueError, AttributeError):
            return 400, b"", ""
        with self.zamok:
            s = self.q("SELECT cas FROM pc WHERE id=?", kto).fetchone()
            if s and int(cas) < s["cas"]:
                return 403, b"", ""        # zopakovaná stará správa
            if kluc == p["kluc"] and self.kv("kluc:" + kto) != znacka:
                self.kv("kluc:" + kto, znacka)
            von = json.dumps(self.plan(p, h, int(cas))).encode()
        return 200, von, mac(k, "odpoved|%s|%s" % (podpis, hashlib.sha256(von).hexdigest()))

    def plan(self, p, h, cas):
        t, id = self.teraz(), p["id"]
        g = lambda x: h.get(x, "")
        if g("vysledok") not in ZNAMY:
            h["vysledok"] = ""
        self.q("INSERT OR REPLACE INTO pc VALUES(?,?,?,?,?,?,?,?,?,?)", id, g("verzia"), g("vysledok"), g("text"), g("rustdesk"), g("zla"), g("predosla"), g("windows"), cas, t)
        n = {"manifest": "", "podpis": "", "navrat_z": self.kv("navrat_z"), "zapni": bool(self.kv("zapni:" + id))}
        if g("vysledok") == "navrat_zlyhal" and self.kv("sos:" + id) != g("zla"):
            self.kv("sos:" + id, g("zla"))
            self.posli("🆘 %s: AjkaDesk %s neprešiel a návrat sa nepodaril. Počítač môže byť bez AjkaDesku, pozri sa naň cez TeamViewer.\n%s" % (self.meno(id), g("zla"), g("text")), [])
        r = self.aktualna()
        # Službu vypol používateľ. Zapne sa iba po povolení človeka, to platí na jedno zapnutie.
        if g("vysledok") == "vypnuta":
            if not n["zapni"] and not self.kv("vypnuta:" + id) and not self.kv("stop") and (g("verzia") or r and self.na_rade(r, id)):
                self.kv("vypnuta:" + id, "1")
                kod = next(x["kod"] for x in self.pocitace() if x["id"] == id)
                self.posli("🔌 %s: %s\nZapnúť tam vzdialený prístup%s?" % (self.meno(id), g("text"), "" if g("verzia") else " a prejsť na AjkaDesk"), [("✅ Zapnúť", "zapni " + kod)])
        elif g("vysledok") in ("ok", "aktualizovane", "opravene"):
            self.kv("zapni:" + id, ""), self.kv("vypnuta:" + id, "")
            n["zapni"] = False
        if not r:
            return n
        v = r["verzia"]
        if g("verzia") == v and g("vysledok") != "nebezi":
            self.q("UPDATE vydane SET vysledok='ok' WHERE verzia=? AND id=? AND vysledok=''", v, id)
        elif g("zla") == v and g("vysledok") in ZLE:
            if self.q("UPDATE vydane SET vysledok='zle' WHERE verzia=? AND id=? AND vysledok<>'zle'", v, id).rowcount:
                self.zlyhalo(r, p, g("text"))
                r = self.aktualna()
        if r and cislo(r["verzia"]) >= cislo(g("verzia")) and self.na_rade(r, id):
            v = r["verzia"]
            self.q("INSERT OR IGNORE INTO vydane(verzia,id,kedy) VALUES(?,?,?)", v, id, t)
            n.update(manifest=base64.b64encode(r["manifest"]).decode(), podpis=base64.b64encode(r["podpis"]).decode())
        return n

    def na_rade(self, r, id):
        p = next((x for x in self.pocitace() if x["id"] == id), None)
        return bool(p) and self.smie(p) and (r["stav"] == "hotova" or id in self.kruh(r))

    def smie(self, p):
        return not p.get("zakaz") and (not p["server"] or bool(self.kv("server:" + p["id"])))

    def kruh(self, r):
        """Komu verzia patrí v dnešnom kruhu. Servery idú až v poslednom a iba povolené po jednom, poradie je pri každej verzii iné."""
        s, zname = self.kv("skusobny"), {x["id"] for x in self.q("SELECT id FROM pc WHERE (rustdesk<>'cudzi' OR verzia<>'') AND (vysledok<>'vypnuta' OR id IN (SELECT substr(k,7) FROM kv WHERE k LIKE 'zapni:%' AND v<>''))")}
        if r["kruh"] == 0:
            return {p["id"] for p in self.pocitace() if p["id"] == s and self.smie(p)}
        vs = [p for p in self.pocitace() if p["id"] in zname and self.smie(p)]
        if r["kruh"] >= 3:
            return {p["id"] for p in vs}
        z = sorted((p["id"] for p in vs if not p["server"] and p["id"] != s), key=lambda i: hashlib.sha256((r["verzia"] + i).encode()).digest())
        return {p["id"] for p in vs if p["id"] == s} | set(z[:3 if r["kruh"] == 1 else max(3, -(-len(z) // 10))])

    def zlyhalo(self, r, p, text):
        n = self.q("SELECT count(*) n FROM vydane WHERE verzia=? AND vysledok='zle'", r["verzia"]).fetchone()["n"]
        if r["kruh"] < 2 or n >= 3:
            self.q("UPDATE verzie SET stav='zastavena' WHERE verzia=?", r["verzia"])
            self.posli("⛔ AjkaDesk %s som zastavil, ďalej sa nerozosiela.\n%s · %s: %s\nPočítač ostal na predošlej verzii a funguje, ak nepíšem inak." % (r["verzia"], p["kod"], p["nazov"], text),
                       [("▶️ Pokračovať", "pokracuj"), ("↩️ Vrátiť všade", "navrat")])

    # ---------- raz za minútu
    def tik(self):
        with self.zamok:
            r = self.q("SELECT * FROM verzie WHERE stav='ide'").fetchone()
            if not r or self.kv("stop"):
                return
            t, v, k = self.teraz(), r["verzia"], r["kruh"]
            c = self.kruh(r)
            st = {x["id"]: x["vysledok"] for x in self.q("SELECT id, vysledok FROM vydane WHERE verzia=?", v)}
            ok = [i for i in c if st.get(i) == "ok"]
            if k == 3:
                if c and (len([i for i in c if st.get(i)]) == len(c) or t - r["kruh_od"] > 7 * 86400):
                    self.q("UPDATE verzie SET stav='hotova' WHERE verzia=?", v)
                    zv = [self.meno(i) for i in c if st.get(i) != "ok"]
                    self.posli("✅ AjkaDesk %s je na %d z %d počítačov.%s" % (v, len(ok), len(c), "\nZvyšné ho dostanú po zapnutí:\n" + "\n".join("• " + x for x in zv[:15]) if zv else ""), [])
                return
            if not c or len(ok) < len(c) or t - r["kruh_od"] < CAKAJ_H[k] * 3600:
                if c and t - r["kruh_od"] > 4 * 86400 and self.kv("visi:%s:%d" % (v, k)) == "":
                    self.kv("visi:%s:%d" % (v, k), "1")
                    self.posli("⏳ AjkaDesk %s čaká, tieto počítače ešte nepotvrdili, že beží:\n%s" % (v, "\n".join("• " + self.meno(i) for i in sorted(c) if st.get(i) != "ok")), [("▶️ Pokračovať bez nich", "dalej"), ("⛔ Zastaviť", "zastav")])
                return
            self.posun(r)

    def posun(self, r):
        v, k = r["verzia"], r["kruh"]
        if k == 0 and self.kv("zakaznici") != "ano":
            if self.kv("pytal") != v:
                self.kv("pytal", v)
                self.posli("✅ AjkaDesk %s beží na skúšobnom počítači bez chyby.\nMá ísť aj na počítače zákazníkov? Pôjde po častiach, pri chybe sa zastaví. Pýtam sa iba prvýkrát, ďalšie verzie pôjdu samy." % v, [("✅ Áno, rozosielať", "povol"), ("⛔ Nie", "zastav")])
            return
        self.q("UPDATE verzie SET kruh=?, kruh_od=? WHERE verzia=?", k + 1, self.teraz(), v)
        r = self.q("SELECT * FROM verzie WHERE verzia=?", v).fetchone()
        n = len(self.kruh(r))
        if k == 0:
            self.posli("🔄 AjkaDesk %s sa aktualizuje, teraz %d počítače. Ďalšie pôjdu samy, ozvem sa, keď bude hotovo alebo sa niečo pokazí." % (v, n), [("⛔ Zastaviť", "zastav")])
        elif k == 2:
            self.posli("🔄 AjkaDesk %s dostávajú všetky počítače, spolu %d." % (v, n), [("⛔ Zastaviť", "zastav")])

    # ---------- príkazy človeka
    def prikaz(self, co, *a):
        """co je "zastav" alebo z tlačidla "zastav:1.5.6-1". Tlačidlo pri staršej správe smie rozosielanie iba zastaviť."""
        co, _, pre = co.partition(":")
        co, *b = co.split(" ", 1)
        a = a or b
        with self.zamok:
            if co == "zapni":
                p = next((x for x in self.pocitace() if a and x["kod"].lower() == a[0].lower()), None)
                if not p:
                    return self.posli("Taký počítač nepoznám.", [])
                self.kv("zapni:" + p["id"], "1")
                return self.posli("🔌 %s · %s: službu zapnem do hodiny, keď bude počítač zapnutý." % (p["kod"], p["nazov"]), [])
            r = self.q("SELECT * FROM verzie WHERE stav IN ('ide','hotova','zastavena') ORDER BY pridane DESC LIMIT 1").fetchone()
            if co == "skusobny":
                p = next((x for x in self.pocitace() if a and x["kod"].lower() == a[0].lower()), None)
                if not p:
                    return self.posli("Taký počítač nepoznám.", [])
                if p["server"]:
                    return self.posli("Server na skúšku nie je vhodný, vyber bežný počítač.", [])
                if p.get("zakaz"):
                    return self.posli("Táto firma s aktualizáciami nesúhlasila, vyber iný počítač.", [])
                self.kv("skusobny", p["id"])
                return self.posli("🧪 Nové verzie AjkaDesku dostane prvý %s · %s." % (p["kod"], p["nazov"]), [])
            if co in ("server", "server-nie"):
                p = next((x for x in self.pocitace() if a and x["kod"].lower() == a[0].lower()), None)
                if not p or not p["server"]:
                    return self.posli("Taký server nepoznám.", [])
                if p.get("zakaz"):
                    return self.posli("Táto firma s aktualizáciami nesúhlasila, AjkaDesk tam nepôjde.", [])
                self.kv("server:" + p["id"], "1" if co == "server" else "")
                return self.posli(("🖥 %s · %s: AjkaDesk dostane, až keď ho majú všetky ostatné počítače." if co == "server" else "🖥 %s · %s: nové verzie AjkaDesku už nedostane.") % (p["kod"], p["nazov"]), [])
            if not r:
                return self.posli("Zatiaľ nemám žiadnu verziu AjkaDesku.", [])
            v = r["verzia"]
            if pre and pre != v:
                if co not in ("zastav", "navrat"):
                    return self.posli("Tá správa patrí k staršej verzii %s, nič som nespravil.\n\n%s" % (pre, self.prehlad()), [])
                co = "zastav"
            if co == "zastav":
                self.kv("stop", "ano")
                self.q("UPDATE verzie SET stav='zastavena' WHERE verzia=?", v)
                self.posli("⛔ AjkaDesk %s sa ďalej nerozosiela. Kto ho už má, tomu ostáva." % v, [("▶️ Pokračovať", "pokracuj"), ("↩️ Vrátiť všade", "navrat")])
            elif co == "pokracuj" and (r["stav"] == "zastavena" or self.kv("stop")):
                self.kv("stop", "")
                self.kv("navrat_z", "")
                self.q("UPDATE verzie SET stav='ide', kruh_od=? WHERE verzia=?", self.teraz(), v)
                self.posli("▶️ AjkaDesk %s pokračuje: %s." % (v, KRUHY[r["kruh"]]), [])
            elif co == "povol" and not self.kv("stop") and r["stav"] == "ide" and r["kruh"] == 0 and self.kv("pytal") == v:
                self.kv("zakaznici", "ano")
                self.posun(r)
            elif co == "dalej" and not self.kv("stop") and r["stav"] == "ide" and r["kruh"] < 3:
                self.posun(r)
            elif co == "navrat":
                self.kv("stop", "ano")
                self.q("UPDATE verzie SET stav='zastavena' WHERE verzia=?", v)
                self.kv("navrat_z", v)
                self.posli("↩️ Počítače s AjkaDeskom %s sa do hodiny od zapnutia vrátia na to, čo mali predtým." % v, [])
            else:
                self.posli(self.prehlad(), [])

    def prehlad(self):
        r = self.q("SELECT * FROM verzie ORDER BY pridane DESC LIMIT 1").fetchone()
        t = ["🖥 AjkaDesk %s: %s" % (r["verzia"], {"ide": "rozosiela sa, " + KRUHY[r["kruh"]], "hotova": "hotové", "zastavena": "zastavené", "stahuje": "sťahuje sa", "nahradena": "nahradené"}[r["stav"]])] if r else []
        for x in self.q("SELECT verzia, count(*) n FROM pc GROUP BY verzia ORDER BY n DESC"):
            t.append("• %s: %d" % (x["verzia"] or "ešte RustDesk", x["n"]))
        z = [self.meno(x["id"]) + ": " + (x["text"] or x["vysledok"]) for x in self.q("SELECT * FROM pc WHERE vysledok IN ('nebezi','stiahnutie','vratene','zlyhala','navrat_zlyhal','vypnuta')")]
        return "\n".join(t + (["", "⚠️ Treba pozrieť:"] + ["• " + x for x in z[:15]] if z else []))

    def strazi(self, najnovsi, vydany):
        """Raz denne: najnovšie vydanie RustDesku a kedy vyšlo. Upozorní, keď zostavovanie alebo podpis zastali."""
        r = self.q("SELECT verzia FROM verzie ORDER BY pridane DESC LIMIT 1").fetchone()
        if self.teraz() - vydany > 10 * 86400 and (not r or cislo(r["verzia"])[:3] < cislo(najnovsi + "-0")[:3]) and self.kv("stoji") != najnovsi:
            self.kv("stoji", najnovsi)
            self.posli("⚠️ RustDesk %s je vonku viac ako 10 dní a AjkaDesk z neho ešte nie je podpísaný. Počítače fungujú na doterajšej verzii. Pozri, či sa zostavil na GitHube a či čaká na podpis na Macu." % najnovsi, [])
