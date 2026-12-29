"""Rozhodne, či treba zostaviť novú verziu. Vypíše tag=, verzia=, treba=ano|nie pre GITHUB_OUTPUT.
Berie iba riadne vydanie RustDesku, ktoré je vonku aspoň cakat_dni. Opravné vydania vychádzajú často hneď po veľkom."""
import datetime as dt, json, os, re, subprocess, sys
from pathlib import Path


def gh(cesta):
    return json.loads(subprocess.run(["gh", "api", cesta], check=True, capture_output=True, text=True).stdout)


def vyber(vydania, nase, n, teraz, chcem=""):
    r = []
    for v in vydania:
        if v["draft"] or v["prerelease"] or not re.fullmatch(r"\d+\.\d+\.\d+", v["tag_name"]):
            continue
        vek = teraz - dt.datetime.fromisoformat(v["published_at"].replace("Z", "+00:00"))
        if v["tag_name"] == chcem or not chcem and vek >= dt.timedelta(days=n["cakat_dni"]):
            r.append(v["tag_name"])
    if not r:
        return None
    t = max(r, key=lambda x: tuple(map(int, x.split("."))))
    verzia = "%s-%d" % (t, n["revizia"])
    return t, verzia, "v" + verzia not in nase


if __name__ == "__main__":
    n = json.loads((Path(__file__).resolve().parent.parent / "nastavenie.json").read_text(encoding="utf-8"))
    x = vyber(gh("repos/rustdesk/rustdesk/releases?per_page=30"), {v["tag_name"] for v in gh("repos/%s/releases?per_page=100" % os.environ["GITHUB_REPOSITORY"])},
              n, dt.datetime.now(dt.timezone.utc), os.environ.get("CHCEM", ""))
    if not x:
        sys.exit("⛔ také vydanie RustDesku nie je" if os.environ.get("CHCEM") else "⛔ nenašiel som žiadne vydanie RustDesku")
    print("tag=%s\nverzia=%s\ntreba=%s" % (x[0], x[1], "ano" if x[2] else "nie"))
