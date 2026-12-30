#!/usr/bin/env python3
"""Povolí technikom pripájanie na konkrétne počítače. Beží na Macu, iba štandardný Python a openssl, vedľa neho musí byť podpis.py.
  python3 pristup.py               vlož riadok z FDC – HelpDesk; samotný Enter iba predĺži platnosť
  python3 pristup.py --zakaz KÓD   počítač zakáže, bežiace spojenie sa ukončí
  python3 pristup.py --zoznam      ukáže, čo je povolené
  python3 pristup.py --posli       znova pošle posledné povolenie, keď sa odoslanie nepodarilo
  pridaj --zalozny                 podpíše záložným kľúčom

Počítač zákazníka prijme pripojenie technika iba vtedy, keď je v tomto podpísanom zozname. HelpDesk ho iba prenáša."""
import argparse, base64, hashlib, json, os, re, subprocess, sys, time
from datetime import datetime
from pathlib import Path
import podpis as P

HLAVA, KONTEXT = b"FDCPRISTUP1\n", b"AjkaDesk pristup v1\n"        # rovnako strazca/povolenie.go a HelpDesk
PLATI = 365 * 86400
SLOVOM = {0: "bez otázky", 1: "s otázkou na obrazovke klienta", 2: "ZAKÁZANÉ"}
NAJVIAC = 200
# Zoznam povolených počítačov majú všetky Macy spoločný cez iCloud Drive. Nie sú v ňom heslá ani kľúče.
ICLOUD = Path(os.environ.get("FDC_ICLOUD", Path.home() / "Library/Mobile Documents/com~apple~CloudDocs"))


def zoznamy():
    return [P.D / "pristup-povolenia.json"] + ([ICLOUD / "FDC" / "pristup-povolenia.json"] if ICLOUD.is_dir() else [])


def nacitaj_zoznam():
    """Najnovší zo zoznamov na tomto Macu a v iCloude."""
    o = {"cislo": 0, "pocitace": {}}
    for f in zoznamy():
        if (f.parent / (".%s.icloud" % f.name)).exists():
            raise P.Zle("zoznam v iCloude ešte nie je stiahnutý, otvor vo Finderi iCloud Drive, priečinok FDC, a skús znova")
        if f.exists():
            u = json.loads(f.read_text(encoding="utf-8"))
            if u["cislo"] > o["cislo"]:
                o = u
    return o


def uloz_zoznam(u):
    for f in zoznamy():
        f.parent.mkdir(mode=0o700, exist_ok=True)
        n = f.with_suffix(".nov")
        n.write_text(json.dumps(u, ensure_ascii=False), encoding="utf-8")
        n.replace(f)


def odtlacok(id):
    return hashlib.sha256(("pristup|" + id).encode()).hexdigest()[:32]


def nacitaj(riadok):
    """Riadok z HelpDesku -> {id: {"kod","rezim"}}. Iba údaje, nič z neho sa nespúšťa."""
    c = riadok.split()
    if not c or c[0] != "FDC-PRISTUP" or len(c) < 2:
        raise P.Zle("toto nie je riadok z FDC – HelpDesk, musí sa začínať FDC-PRISTUP")
    o = {}
    for x in c[1:]:
        m = re.fullmatch(r"([A-Z0-9][A-Z0-9-]{1,29}):([0-9a-f]{32}):([01])", x)
        if not m or m[2] in o:
            raise P.Zle("riadok nie je celý, skopíruj ho znova ťuknutím")
        o[m[2]] = {"kod": m[1], "rezim": int(m[3])}
    return o


def zmeny(stare, nove):
    """Čo sa zmení, ľudskou rečou. ⚠️ je pri všetkom, čo by mohlo byť podvrhnuté."""
    o, kody = [], {v["kod"]: i for i, v in stare.items() if v["rezim"] != 2}
    for i, v in nove.items():
        s = stare.get(i)
        t = "%s: %s" % (v["kod"], SLOVOM[v["rezim"]])
        if s and s["rezim"] == v["rezim"] and s["kod"] == v["kod"]:
            t += " (bez zmeny)"
        if s and s["rezim"] == 1 and v["rezim"] == 0:
            t = "⚠️ " + t + ". Doteraz sa klienta pýtalo, teraz by sa NEPÝTALO."
        if s and s["rezim"] == 2 and v["rezim"] != 2:
            t = "⚠️ " + t + ". Tento počítač si zakázal, teraz by sa znova povolil."
        if s and s["kod"] != v["kod"]:
            t = "⚠️ " + t + ". Doteraz mal kód %s." % s["kod"]
        if kody.get(v["kod"], i) != i:
            t = "⚠️ " + t + ". Pod týmto kódom bol doteraz INÝ počítač, povoľ iba po preinštalovaní."
        o.append(t)
    return o


def povolenie(pocitace, teraz, posledne=0):
    if len(pocitace) > NAJVIAC:
        raise P.Zle("naraz sa dá povoliť najviac %d počítačov" % NAJVIAC)
    c = max(int(teraz), posledne + 1)
    return c, json.dumps({"schema": 1, "cislo": c, "do": c + PLATI, "pocitace": {odtlacok(i): v["rezim"] for i, v in pocitace.items()}}, sort_keys=True, separators=(",", ":")).encode()


def posli(f):
    if not P.POSLI.exists():
        raise P.Zle("povolenie je podpísané, ale chýba %s" % P.POSLI)
    print("Posielam povolenie HelpDesku. Teraz zadaj heslo k FDCS2, môže ho pýtať dvakrát.", flush=True)
    if subprocess.run(["bash", str(P.POSLI), str(f)]).returncode:
        raise P.Zle("povolenie je podpísané, ale neodoslané. Spusti: python3 %s --posli" % sys.argv[0])
    print("✅ Hotovo. Výsledok príde do FDC – HelpDesk.")


def main():
    a = argparse.ArgumentParser()
    a.add_argument("--zakaz")
    a.add_argument("--zoznam", action="store_true")
    a.add_argument("--posli", action="store_true")
    a.add_argument("--zalozny", action="store_true")
    a = a.parse_args()
    u = nacitaj_zoznam()
    if len(zoznamy()) < 2:
        print("⚠️ iCloud Drive na tomto Macu nie je zapnutý. Zoznam povolených počítačov by sa na druhom Macu nezhodoval.")
    subor = lambda c: P.BALIKY / ("AjkaDesk-pristup-%d.ajkadesk" % c)
    if a.zoznam:
        for v in sorted(u["pocitace"].values(), key=lambda v: v["kod"]):
            print("  %s: %s" % (v["kod"], SLOVOM[v["rezim"]]))
        print("Platí do %s." % datetime.fromtimestamp(u["cislo"] + PLATI).strftime("%d. %m. %Y") if u["cislo"] else "Zatiaľ nie je nič povolené.")
        return
    if a.posli:
        if not u["cislo"] or not subor(u["cislo"]).exists():
            raise P.Zle("na tomto Macu nie je čo poslať")
        return posli(subor(u["cislo"]))
    if a.zakaz:
        nove = {i: dict(v, rezim=2) for i, v in u["pocitace"].items() if v["kod"] == a.zakaz.upper()}
        if not nove:
            raise P.Zle("počítač %s v zozname nie je, pripojiť sa naň nedá" % a.zakaz[:30])
    else:
        try:
            import readline  # noqa: F401  bez neho Terminál na Macu odreže riadok po 1024 znakoch
        except ImportError:
            pass
        r = input("Vlož riadok z FDC – HelpDesk a stlač Enter (samotný Enter iba predĺži platnosť):\n").strip()
        nove = nacitaj(r) if r else {}
        if not nove and not u["pocitace"]:
            raise P.Zle("zatiaľ nie je čo predĺžiť, najprv napíš vo FDC – HelpDesk /pristup zapni KÓD")
    print("\n" + ("\n".join("  " + x for x in zmeny(u["pocitace"], nove)) or "  Bez zmeny, iba nová platnosť na rok (počítačov: %d)." % len(u["pocitace"])))
    if input("\nSedí to s tým, čo si chcel(a)? Napíš ano: ").strip().lower() not in ("ano", "áno"):
        raise P.Zle("nič sa nezmenilo")
    vsetky = {**{i: v for i, v in u["pocitace"].items() if i in nove or v["kod"] not in {x["kod"] for x in nove.values()} or v["rezim"] == 2}, **nove}
    # Preinštalovaný počítač má nové id. To staré sa zakáže, nech pod jeho kódom neostane platné povolenie.
    for i, v in u["pocitace"].items():
        if i not in vsetky:
            vsetky[i] = dict(v, rezim=2)
    c, m = povolenie(vsetky, time.time(), u["cislo"])
    k = "zalozny" if a.zalozny else "hlavny"
    print("Zadaj heslo ku kľúču (%s)." % k, flush=True)
    s = P.podpis(m, P.D / ("ajkadesk-%s.key" % k), P.D / ("ajkadesk-%s.pem" % k), KONTEXT)
    P.BALIKY.mkdir(mode=0o700, exist_ok=True)
    subor(c).write_bytes(HLAVA + base64.b64encode(s) + b"\n" + m)
    uloz_zoznam({"cislo": c, "pocitace": vsetky})
    print("✅ Podpísané, platí rok.")
    posli(subor(c))


if __name__ == "__main__":
    try:
        main()
    except (P.Zle, OSError, KeyError, ValueError, EOFError) as e:
        sys.exit("⛔ Nedokončené: %s" % e)
