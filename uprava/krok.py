"""Vypíše príkazy kroku z oficiálneho zostavovania RustDesku, aby sme verzie nástrojov nemuseli udržiavať sami.
python3 krok.py PRIECINOK_RUSTDESK SUBOR.yml ULOHA "Názov kroku" [matrix.job.x=hodnota ...]
python3 krok.py PRIECINOK_RUSTDESK SUBOR.yml --premenne NAZOV ...     (do GITHUB_ENV)
Čo sa nedá doplniť alebo nájsť, skončí chybou."""
import re, sys
from pathlib import Path
import yaml


def nacitaj(koren, subor):
    return yaml.safe_load((Path(koren) / ".github/workflows" / subor).read_text(encoding="utf-8"))


def krok(w, uloha, nazov, hodnoty):
    r = [s for s in w["jobs"][uloha]["steps"] if s.get("name") == nazov and "run" in s]
    if len(r) != 1:
        sys.exit("⛔ krok „%s“ v RustDesku nie je alebo ich je viac" % nazov)
    h = {"env." + k: str(v) for k, v in (w.get("env") or {}).items() if "${{" not in str(v)}
    h.update(hodnoty)

    def dopln(m):
        if m[1] not in h:
            sys.exit("⛔ krok „%s“ potrebuje neznámu hodnotu %s" % (nazov, m[1]))
        return h[m[1]]
    return re.sub(r"\$\{\{\s*([^}]+?)\s*\}\}", dopln, r[0]["run"])


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8", newline="\n")
    w = nacitaj(*sys.argv[1:3])
    if sys.argv[3] == "--premenne":
        for n in sys.argv[4:]:
            v = str(w["env"][n])
            if not re.fullmatch(r"[\w.+-]+", v):
                sys.exit("⛔ zlá hodnota " + n)
            print("%s=%s" % (n, v))
    else:
        print(krok(w, sys.argv[3], sys.argv[4], dict(x.split("=", 1) for x in sys.argv[5:])))
