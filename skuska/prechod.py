"""Skúška na dočasnom Windowse pri zostavovaní, pred vydaním. Nikdy nespúšťaj na skutočnom počítači.
Oficiálny RustDesk s vlastným serverom -> AjkaDesk -> novšia verzia -> pokazená verzia (návrat) -> návrat na pokyn.
python prechod.py HLAVNY.msi NOVSI.msi TAG STRAZCA_SKUSKA.exe PRIECINOK"""
import base64, hashlib, http.server, json, os, re, shutil, subprocess, sys, threading, time, urllib.request, zipfile
from pathlib import Path
TU = Path(__file__).resolve().parent
sys.path.insert(0, str(TU.parent / "helpdesk"))
import ajkadesk as A

if os.environ.get("GITHUB_ACTIONS") != "true":
    sys.exit("⛔ iba na dočasnom počítači GitHubu")
SRV = ("https://github.com/rustdesk/rustdesk-server/releases/download/1.1.16/rustdesk-server-windows-x86_64-unsigned.zip", "b865a3a62fc8755b45480c508f1c4871c3338590408dda8c58c7e9c373b7adb0")
hlavny, novsi, tag, strazca, W = Path(sys.argv[1]).resolve(), Path(sys.argv[2]).resolve(), sys.argv[3], Path(sys.argv[4]).resolve(), Path(sys.argv[5]).resolve()
W.mkdir(parents=True)
PF, DIR = Path(r"C:\Program Files"), Path(r"C:\Program Files\FDC AjkaDesk")
NAST = Path(r"C:\Windows\ServiceProfiles\LocalService\AppData\Roaming")
HESLO = "Skusobne-Heslo-1"


def run(*a, ok=True, t=900):
    r = subprocess.run([str(x) for x in a], capture_output=True, timeout=t)
    o = (r.stdout + r.stderr).decode("utf-8", "replace").strip()
    if ok and r.returncode:
        raise SystemExit("⛔ %s -> %d %s" % (a[0], r.returncode, o))
    return o


def exe(p, *a, **k): return run(PF / p / (p + ".exe"), *a, **k)
def toml(p, s=""): return (NAST / p / "config" / (p + s + ".toml")).read_text(encoding="utf-8")
def hodnota(t, m): return re.search(r"(?m)^%s\s*=\s*(.*)$" % re.escape(m), t)[1].strip().strip("'\"")
def bezi(p): return "RUNNING" in run("sc", "query", p, ok=False)


def cakaj(co, f, s=180):
    k = time.time() + s
    while time.time() < k:
        try:
            if f(): return print("  ✓", co, flush=True)
        except (OSError, TypeError): pass
        time.sleep(3)
    raise SystemExit("⛔ nedočkal som sa: " + co)


def tvrd(co, x):
    if not x: raise SystemExit("⛔ neplatí: " + co)
    print("  ✓", co, flush=True)


def stiahni(u, kam):
    with urllib.request.urlopen(u, timeout=120) as o, open(kam, "wb") as f: shutil.copyfileobj(o, f)


print("1. server", flush=True)
stiahni(SRV[0], W / "s.zip")
tvrd("odtlačok servera", hashlib.sha256((W / "s.zip").read_bytes()).hexdigest() == SRV[1])
zipfile.ZipFile(W / "s.zip").extractall(W / "s")
sd = W / "s/x86_64"
procesy = [subprocess.Popen([str(sd / x)], cwd=sd, stdout=open(W / (x + ".txt"), "w"), stderr=subprocess.STDOUT) for x in ("hbbs.exe", "hbbr.exe")]
cakaj("kľúč servera", lambda: (sd / "id_ed25519.pub").read_text().strip(), 30)
srvkluc = (sd / "id_ed25519.pub").read_text().strip()

print("2. oficiálny RustDesk", tag, flush=True)
rd = W / "rd.msi"
stiahni("https://github.com/rustdesk/rustdesk/releases/download/%s/rustdesk-%s-x86_64.msi" % (tag, tag), rd)
run("msiexec", "/i", rd, "/qn", "/norestart")
cakaj("RustDesk beží", lambda: bezi("RustDesk"))
time.sleep(10)
for k, v in (("key", srvkluc), ("custom-rendezvous-server", "127.0.0.1")): exe("RustDesk", "--option", k, v)
exe("RustDesk", "--password", HESLO)
cakaj("RustDesk prijal server", lambda: "127.0.0.1" in toml("RustDesk", "2") and hodnota(toml("RustDesk"), "key_confirmed") == "true" and hodnota(toml("RustDesk"), "password"))
ID, PWD, SALT = exe("RustDesk", "--get-id"), hodnota(toml("RustDesk"), "password"), hodnota(toml("RustDesk"), "salt")
tvrd("RustDesk má ID", re.fullmatch(r"\d{6,}", ID))

print("3. HelpDesk a strážca", flush=True)
run("openssl", "genrsa", "-out", W / "k", "3072"); run("openssl", "rsa", "-in", W / "k", "-pubout", "-out", W / "v.pem")
pc = {"id": "ab" * 16, "kod": "SK-001", "nazov": "Skúška", "kluc": "07" * 32, "server": False}
hd = A.AjkaDesk(W / "hd", [(W / "v.pem").read_text()], lambda: [pc], lambda t, b: print("  [Telegram]", t.replace("\n", " | "), flush=True))
hd.prikaz("skusobny", "SK-001")


class H(http.server.BaseHTTPRequestHandler):
    def log_message(s, *a): pass
    def do_GET(s):
        c = hd.subor(s.path.removeprefix("/ad/"))
        s.send_response(200 if c else 404); s.send_header("Content-Length", str(c.stat().st_size if c else 0)); s.end_headers()
        if c:
            with open(c, "rb") as f: shutil.copyfileobj(f, s.wfile)
    def do_POST(s):
        k, t, p = hd.odpoved(s.headers.get("X-Fdc-Kto"), s.headers.get("X-Fdc-Cas"), s.headers.get("X-Fdc-Podpis"), s.rfile.read(int(s.headers["Content-Length"])))
        s.send_response(k); s.send_header("X-Fdc-Podpis", p); s.send_header("Content-Length", str(len(t))); s.end_headers(); s.wfile.write(t)


threading.Thread(target=http.server.ThreadingHTTPServer(("127.0.0.1", 17462), H).serve_forever, daemon=True).start()
os.environ["AJKADESK_SKUSKA_KLUC"] = str(W / "v.pem")
(W / "n.json").write_text(json.dumps({"helpdesk": "http://127.0.0.1:17462", "id": pc["id"], "kluc": A.odvod(pc["kluc"]).hex(), "server": "127.0.0.1"}))
tvrd("strážca sa nainštaloval", run(strazca, "--instaluj", W / "n.json") == "ok")
tvrd("úloha existuje", "FDC AjkaDesk strazca" in run("schtasks", "/Query", "/TN", "FDC AjkaDesk strazca"))
run("schtasks", "/Change", "/TN", "FDC AjkaDesk strazca", "/DISABLE")     # v skúške behy spúšťame sami


def vydaj(v, msi):
    x = lambda n, c: {"meno": n, "velkost": c.stat().st_size, "sha256": hashlib.sha256(c.read_bytes()).hexdigest()}
    m = json.dumps({"schema": 1, "verzia": v, "commit": "x", "povod": A.ZDROJ + "v%s/" % v, "msi": x("AjkaDesk-%s-x86_64.msi" % v, msi), "strazca": x("AjkaDesk-strazca.exe", strazca)}).encode()
    (W / "m").write_bytes(A.KONTEXT + m)
    run("openssl", "dgst", "-sha256", "-sign", W / "k", "-out", W / "p", W / "m")
    hd.prijmi_vydanie(m, (W / "p").read_bytes())
    hd.stiahni(lambda u, timeout: open(msi if u.endswith("msi") else strazca, "rb"))


def beh(ok=True):
    o = run(DIR / "AjkaDesk-strazca.exe", "--beh", ok=ok, t=1500)
    st = json.loads((DIR / "stav.json").read_text(encoding="utf-8"))
    print("  stav:", st.get("verzia"), st["vysledok"], st.get("text", ""), o, flush=True)
    return st


def rovnake(v):
    tvrd("AjkaDesk %s beží" % v, bezi("AjkaDesk"))
    tvrd("ID ostalo", exe("AjkaDesk", "--get-id") == ID)
    t = toml("AjkaDesk")
    tvrd("server ho prijal", hodnota(t, "key_confirmed") == "true")
    tvrd("trvalé heslo ostalo", hodnota(t, "password") == PWD and hodnota(t, "salt") == SALT)
    tvrd("RustDesk je vypnutý", not bezi("RustDesk") and "DISABLED" in run("sc", "qc", "RustDesk"))


try:
    print("4. pokazený prvý AjkaDesk: RustDesk musí ostať", flush=True)
    zly = W / "zly.msi"; zly.write_bytes(b"toto nie je instalacka" * 1000)
    vydaj("0.0.1-1", zly)
    st = beh(ok=False)
    tvrd("vrátil sa", st["vysledok"] == "vratene")
    cakaj("RustDesk znova beží", lambda: bezi("RustDesk") and exe("RustDesk", "--get-id") == ID)

    print("5. prechod na AjkaDesk", flush=True)
    v1, v2 = tag + "-1", tag + "-2"
    vydaj(v1, hlavny)
    tvrd("prechod", beh()["vysledok"] == "aktualizovane"); rovnake(v1)
    tvrd("verzia programu", exe("AjkaDesk", "--version") == tag)

    print("6. aktualizácia", flush=True)
    vydaj(v2, novsi)
    tvrd("aktualizácia", beh()["verzia"] == v2); rovnake(v2)

    print("7. pokazená aktualizácia", flush=True)
    vydaj("999.0.0-1", zly)
    st = beh(ok=False)
    tvrd("vrátil sa na " + v2, st["verzia"] == v2 and st["vysledok"] == "vratene"); rovnake(v2)

    print("8. návrat na pokyn", flush=True)
    hd.kv("navrat_z", v2)
    tvrd("vrátil sa na " + v1, beh(ok=False)["verzia"] == v1); rovnake(v1)

    print("9. zastavená služba", flush=True)
    run("sc", "stop", "AjkaDesk", ok=False); time.sleep(8)
    beh(ok=False); cakaj("AjkaDesk znova beží", lambda: bezi("AjkaDesk"))
    print("✅ všetko prešlo", flush=True)
finally:
    z = DIR / "zaznam.txt"
    if z.exists(): print(z.read_text(encoding="utf-8"))
    for p in procesy: p.kill()
