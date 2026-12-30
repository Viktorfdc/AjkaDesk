#!/usr/bin/env python3
"""Overí nové vydanie AjkaDesku a podpíše ho. Beží na Macu, iba štandardný Python, openssl a gh.
  python3 podpis.py                 overí najnovšie vydanie, opýta sa na heslo ku kľúču, vyrobí balík a pošle ho HelpDesku
                                    (keď sa odoslanie nepodarí, ten istý príkaz ho zopakuje bez nového podpisu)
  python3 podpis.py --iba-over      iba overí
  python3 podpis.py --schval COMMIT schváli novú úpravu nášho kódu (iba keď sme ju spolu menili)
  python3 podpis.py --zalozny --zrus-hlavny   podpíše záložným kľúčom a hlavný zneplatní na všetkých počítačoch

Overuje sa: doklad GitHubu, že súbory vznikli na jeho počítačoch presne zo schváleného commitu, a že použitý RustDesk
je oficiálne vydanie. Kto ovládne iba náš účet na GitHube, vie zmeniť kód alebo súbory, no tieto kontroly neprejde."""
import argparse, base64, hashlib, json, os, re, shutil, ssl, subprocess, sys, tempfile, urllib.request
from pathlib import Path

REPO = "Viktorfdc/AjkaDesk"
ZDROJ = "https://github.com/%s/releases/download/" % REPO
KONTEXT = b"AjkaDesk manifest v1\n"
D = Path(os.environ.get("FDC_PODPIS", Path.home() / "FDC-podpis"))
SCHVALENY, VYDANE = D / "ajkadesk-schvaleny-commit.txt", D / "ajkadesk-podpisane.json"
POSLANE, BALIKY = D / "ajkadesk-poslane.txt", D / "ajkadesk-baliky"
POSLI = D / "posli-ajkadesk.sh"          # má adresu nášho servera, preto je iba na Macu, nie vo verejnom úložisku


class Zle(Exception):
    pass


# Python z python.org nemá na Macu certifikáty, vtedy použi systémové. Overovanie ostáva zapnuté.
if "SSL_CERT_FILE" not in os.environ and not os.path.exists(ssl.get_default_verify_paths().openssl_cafile) and os.path.exists("/etc/ssl/cert.pem"):
    os.environ["SSL_CERT_FILE"] = "/etc/ssl/cert.pem"


def spusti(*a, **k):
    r = subprocess.run(a, capture_output=True, **k)
    if r.returncode:
        raise Zle("%s: %s" % (Path(a[0]).name, r.stderr.decode(errors="replace").strip()[-600:]))
    return r.stdout


def stiahni(url, kam, najviac=300 << 20):
    with urllib.request.urlopen(url, timeout=60) as o, open(kam, "wb") as f:
        n = 0
        while b := o.read(1 << 20):
            n += len(b)
            if n > najviac:
                raise Zle("súbor je príliš veľký: " + url)
            f.write(b)


def cislo(v):
    m = re.fullmatch(r"(\d{1,4})\.(\d{1,4})\.(\d{1,4})-(\d{1,4})", v)
    if not m:
        raise Zle("zlé číslo verzie: %r" % v)
    return tuple(map(int, m.groups()))


def najnovsia():
    with urllib.request.urlopen("https://github.com/%s/releases/latest" % REPO, timeout=30) as o:
        v = o.geturl().rsplit("/", 1)[-1]
    if not v.startswith("v"):
        raise Zle("na GitHube zatiaľ nie je žiadne vydanie")
    cislo(v[1:])
    return v[1:]


def odtlacok(c):
    return hashlib.sha256(Path(c).read_bytes()).hexdigest()


def over_povod(d, verzia, schvaleny, gh="gh", oficialny=None):
    """d = priečinok so stiahnutými súbormi vydania. Vráti povod.json, inak vyhodí Zle."""
    msi = "AjkaDesk-%s-x86_64.msi" % verzia
    for n in (msi, "AjkaDesk-strazca.exe", "povod.json"):
        spusti(gh, "attestation", "verify", str(d / n), "--bundle", str(d / "doklad.jsonl"), "--repo", REPO,
               "--signer-workflow", REPO + "/.github/workflows/zostav.yml", "--source-digest", schvaleny, "--signer-digest", schvaleny, "--deny-self-hosted-runners")
    p = json.loads((d / "povod.json").read_text(encoding="utf-8"))
    if p["verzia"] != verzia or p["commit"] != schvaleny or not verzia.startswith(p["rustdesk_tag"] + "-"):
        raise Zle("povod.json nesedí s vydaním")
    for k, n in (("msi", msi), ("strazca", "AjkaDesk-strazca.exe")):
        if p[k]["meno"] != n or p[k]["sha256"] != odtlacok(d / n) or p[k]["velkost"] != (d / n).stat().st_size:
            raise Zle("nesedí odtlačok súboru " + n)
    if (oficialny or oficialny_commit)(p["rustdesk_tag"]) != p["rustdesk_commit"]:
        raise Zle("zdrojový kód nie je oficiálne vydanie RustDesku %s" % p["rustdesk_tag"])
    return p


def oficialny_commit(tag):
    if not re.fullmatch(r"\d+\.\d+\.\d+", tag):
        raise Zle("zlé označenie vydania RustDesku")
    r = dict(reversed(x.split("\t")) for x in spusti("git", "ls-remote", "https://github.com/rustdesk/rustdesk", "refs/tags/" + tag, "refs/tags/%s^{}" % tag).decode().splitlines())
    return r.get("refs/tags/%s^{}" % tag) or r.get("refs/tags/" + tag)


def manifest(p, zrus=()):
    m = {"schema": 1, "verzia": p["verzia"], "commit": p["commit"], "msi": p["msi"], "strazca": p["strazca"], "povod": ZDROJ + "v%s/" % p["verzia"]}
    if zrus:
        m["zrus_kluce"] = list(zrus)
    return json.dumps(m, sort_keys=True).encode()


def podpis(m, kluc, verejny, kontext=KONTEXT):
    with tempfile.TemporaryDirectory() as t:
        a, s = Path(t) / "m", Path(t) / "s"
        a.write_bytes(kontext + m)
        # Heslo si vypýta openssl priamo v Termináli, tento skript ho nevidí.
        if subprocess.run(["openssl", "dgst", "-sha256", "-sign", str(kluc), "-out", str(s), str(a)]).returncode:
            raise Zle("podpis sa nepodaril, asi zlé heslo")
        spusti("openssl", "dgst", "-sha256", "-verify", str(verejny), "-signature", str(s), str(a))
        return s.read_bytes()


def der_odtlacok(pem):
    return hashlib.sha256(base64.b64decode("".join(x for x in Path(pem).read_text().splitlines() if "-----" not in x))).hexdigest()


def posli(v):
    """Odovzdá podpísaný balík HelpDesku. Heslo k FDCS2 si vypýta ssh priamo v Termináli."""
    if not POSLI.exists():
        raise Zle("verzia %s je podpísaná, ale chýba %s" % (v, POSLI))
    print("Posielam verziu %s HelpDesku. Teraz zadaj heslo k FDCS2, môže ho pýtať dvakrát." % v, flush=True)
    if subprocess.run(["bash", str(POSLI), str(BALIKY / ("AjkaDesk-%s.ajkadesk" % v))]).returncode:
        raise Zle("verzia %s je podpísaná, ale neodoslaná. Spusti ten istý príkaz znova, podpisovať už netreba." % v)
    POSLANE.write_text(v + "\n")


def main():
    a = argparse.ArgumentParser()
    a.add_argument("--iba-over", action="store_true")
    a.add_argument("--schval")
    a.add_argument("--zalozny", action="store_true")
    a.add_argument("--zrus-hlavny", action="store_true")
    a = a.parse_args()
    if a.schval:
        if not re.fullmatch(r"[0-9a-f]{40}", a.schval):
            raise Zle("commit má 40 znakov 0-9 a-f")
        SCHVALENY.write_text(a.schval + "\n")
        print("✅ Schválený commit", a.schval)
        return
    if a.zrus_hlavny and not a.zalozny:
        raise Zle("hlavný kľúč sa ruší iba záložným, pridaj --zalozny")
    if not SCHVALENY.exists():
        raise Zle("chýba schválený commit, najprv --schval")
    gh = shutil.which("gh") or next((x for x in (str(D / "nastroje/gh"), "/opt/homebrew/bin/gh", "/usr/local/bin/gh") if Path(x).exists()), None)
    if not gh:
        raise Zle("chýba program gh, nainštaluj ho z https://cli.github.com")
    v = najnovsia()
    hotove = json.loads(VYDANE.read_text()) if VYDANE.exists() else []
    if hotove and cislo(v) <= max(map(cislo, hotove)) and not a.iba_over:
        v = max(hotove, key=cislo)
        if POSLANE.exists() and POSLANE.read_text().strip() == v:
            print("✅ Nič nové, verzia %s je už podpísaná a odoslaná." % v)
        else:
            posli(v)
        return
    with tempfile.TemporaryDirectory() as t:
        t = Path(t)
        print("Sťahujem a overujem AjkaDesk %s…" % v)
        for n in ("AjkaDesk-%s-x86_64.msi" % v, "AjkaDesk-strazca.exe", "povod.json", "doklad.jsonl"):
            stiahni(ZDROJ + "v%s/%s" % (v, n), t / n)
        p = over_povod(t, v, SCHVALENY.read_text().strip(), gh)
    print("✅ Vznikol na počítačoch GitHubu zo schváleného kódu a z oficiálneho RustDesku %s." % p["rustdesk_tag"])
    if a.iba_over:
        return
    k = "zalozny" if a.zalozny else "hlavny"
    m = manifest(p, [der_odtlacok(D / "ajkadesk-hlavny.pem")] if a.zrus_hlavny else ())
    print("Zadaj heslo ku kľúču (%s). Tým verziu %s schváliš." % (k, v), flush=True)
    s = podpis(m, D / ("ajkadesk-%s.key" % k), D / ("ajkadesk-%s.pem" % k))
    BALIKY.mkdir(mode=0o700, exist_ok=True)
    (BALIKY / ("AjkaDesk-%s.ajkadesk" % v)).write_bytes(b"FDCAJKADESK1\n" + base64.b64encode(s) + b"\n" + m)
    VYDANE.write_text(json.dumps(hotove + [v]))
    print("✅ Podpísané.")
    posli(v)


if __name__ == "__main__":
    try:
        main()
    except (Zle, OSError, KeyError, ValueError) as e:
        sys.exit("⛔ Nedokončené: %s" % e)
