"""Zapíše povod.json: z čoho vydanie vzniklo a odtlačky súborov. GitHub k nemu pridá doklad o pôvode, Mac ho pred podpisom overí.
python3 povod.py PRIECINOK VERZIA TAG RUSTDESK_COMMIT NAS_COMMIT"""
import hashlib, json, re, sys
from pathlib import Path

d, verzia, tag, rd, nas = Path(sys.argv[1]), *sys.argv[2:]
msi, strazca = "AjkaDesk-%s-x86_64.msi" % verzia, "AjkaDesk-strazca.exe"
if {x.name for x in d.iterdir()} != {msi, strazca} or not verzia.startswith(tag + "-") or not all(re.fullmatch("[0-9a-f]{40}", x) for x in (rd, nas)):
    sys.exit("⛔ čakám iba %s a %s" % (msi, strazca))
x = lambda n: {"meno": n, "velkost": (d / n).stat().st_size, "sha256": hashlib.sha256((d / n).read_bytes()).hexdigest()}
(d / "povod.json").write_text(json.dumps({"verzia": verzia, "rustdesk_tag": tag, "rustdesk_commit": rd, "commit": nas, "msi": x(msi), "strazca": x(strazca)}, indent=1), encoding="utf-8")
