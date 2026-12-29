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
PLOCHA = Path(r"C:\Users\Public\Desktop")
def bezi(p): return "RUNNING" in run("sc", "query", p, ok=False)


def cakaj(co, f, s=180):
    k = time.time() + s
    while time.time() < k:
        try:
            if f(): return print("  ✓", co, flush=True)
        except (OSError, TypeError, IndexError, KeyError): pass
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
server = lambda x: subprocess.Popen([str(sd / x)], cwd=sd, stdout=open(W / (x + ".txt"), "a"), stderr=subprocess.STDOUT)
procesy = [server(x) for x in ("hbbs.exe", "hbbr.exe")]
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


# ---------- prístup technikov: malý HelpDesk podľa ROZHRANIE-PRISTUP.md
import hmac as _h
hm = lambda k, x: _h.new(k, x if isinstance(x, bytes) else x.encode(), "sha256").digest()
PK = hm(A.odvod(pc["kluc"]), "pristup-v1")
PR = {"zapnuty": False, "odpoved": {}, "otazky": [], "udalosti": []}


def aes(smer, iv, b, d=()):
    return subprocess.run(["openssl", "enc", "-aes-256-cbc", *d, "-K", hm(PK, "enc|" + smer).hex(), "-iv", iv.hex()], input=b, capture_output=True, check=True).stdout


def pristup(s):
    b = s.rfile.read(int(s.headers["Content-Length"]))
    cas, pod = s.headers["X-Fdc-Cas"], s.headers["X-Fdc-Podpis"]
    if not PR["zapnuty"] or not _h.compare_digest(pod, hm(PK, "pristup|%s|%s|%s" % (pc["id"], cas, hashlib.sha256(b).hexdigest())).hex()) \
            or not _h.compare_digest(b[-32:], hm(hm(PK, "mac|hore"), pc["id"].encode() + b[:-32])):
        s.send_response(404); s.send_header("Content-Length", "0"); s.end_headers(); return
    t = aes("hore", b[4:20], b[20:-32], ["-d"])
    q = json.loads(t[4:4 + int.from_bytes(t[:4], "big")])
    PR["otazky"].append(q); PR["udalosti"] += q["udalosti"]
    j = json.dumps({"povol": None, "nastav": None, "zrus": [], "odpoj": False, "udalosti_ok": [u["id"] for u in q["udalosti"]], "dalsi_o": 2, **PR["odpoved"]}).encode()
    iv = os.urandom(16)
    o = b"FDC1" + iv + aes("dole", iv, len(j).to_bytes(4, "big") + j)
    o += hm(hm(PK, "mac|dole"), pc["id"].encode() + o)
    s.send_response(200); s.send_header("X-Fdc-Podpis", hm(PK, "pristup-odpoved|%s|%s" % (pod, hashlib.sha256(o).hexdigest())).hex())
    s.send_header("Content-Length", str(len(o))); s.end_headers(); s.wfile.write(o)


class H(http.server.BaseHTTPRequestHandler):
    def log_message(s, *a): pass
    def do_GET(s):
        c = hd.subor(s.path.removeprefix("/ad/"))
        s.send_response(200 if c else 404); s.send_header("Content-Length", str(c.stat().st_size if c else 0)); s.end_headers()
        if c and PR.get("vypadok"): s.wfile.write(open(c, "rb").read(1 << 20)); s.wfile.flush(); s.close_connection = True; s.connection.shutdown(2)
        elif c:
            with open(c, "rb") as f: shutil.copyfileobj(f, s.wfile)
    def do_POST(s):
        if s.path == "/ad?op=pristup": return pristup(s)
        k, t, p = hd.odpoved(s.headers.get("X-Fdc-Kto"), s.headers.get("X-Fdc-Cas"), s.headers.get("X-Fdc-Podpis"), s.rfile.read(int(s.headers["Content-Length"])))
        s.send_response(k); s.send_header("X-Fdc-Podpis", p); s.send_header("Content-Length", str(len(t))); s.end_headers(); s.wfile.write(t)


threading.Thread(target=http.server.ThreadingHTTPServer(("127.0.0.1", 17462), H).serve_forever, daemon=True).start()
shutil.copy(W / "v.pem", r"C:\ajkadesk-skuska.pem")
(W / "n.json").write_text(json.dumps({"helpdesk": "http://127.0.0.1:17462", "id": pc["id"], "kluc": A.odvod(pc["kluc"]).hex(), "server": "127.0.0.1"}))
tvrd("strážca sa nainštaloval", run(strazca, "--instaluj", W / "n.json") == "ok")
tvrd("úloha existuje", "FDC AjkaDesk strazca" in run("schtasks", "/Query", "/TN", "FDC AjkaDesk strazca"))


def vydaj(v, msi):
    x = lambda n, c: {"meno": n, "velkost": c.stat().st_size, "sha256": hashlib.sha256(c.read_bytes()).hexdigest()}
    m = json.dumps({"schema": 1, "verzia": v, "commit": "x", "povod": A.ZDROJ + "v%s/" % v, "msi": x("AjkaDesk-%s-x86_64.msi" % v, msi), "strazca": x("AjkaDesk-strazca.exe", strazca)}).encode()
    (W / "m").write_bytes(A.KONTEXT + m)
    run("openssl", "dgst", "-sha256", "-sign", W / "k", "-out", W / "p", W / "m")
    hd.prijmi_vydanie(m, (W / "p").read_bytes())
    hd.stiahni(lambda u, timeout: open(msi if u.endswith("msi") else strazca, "rb"))


def beh(ok=True):
    # Cez naplánovanú úlohu, teda pod účtom SYSTEM ako na skutočnom počítači.
    ul = lambda p: run("powershell", "-NoProfile", "-Command", "(Get-ScheduledTask 'FDC AjkaDesk strazca' | Get-ScheduledTaskInfo)." + p + "; (Get-ScheduledTask 'FDC AjkaDesk strazca').State").split()
    run("schtasks", "/Run", "/TN", "FDC AjkaDesk strazca")
    k = time.time() + 1500
    time.sleep(2)
    while (x := ul("LastTaskResult"))[-1] != "Ready":
        if time.time() > k: raise SystemExit("⛔ strážca neskončil: %s" % x)
        time.sleep(3)
    o = "kód " + x[0]
    if ok and x[0] != "0": print((DIR / "zaznam.txt").read_text(encoding="utf-8")); raise SystemExit("⛔ strážca skončil s kódom " + x[0])
    st = json.loads((DIR / "stav.json").read_text(encoding="utf-8"))
    print("  stav:", st.get("verzia"), st["vysledok"], st.get("text", ""), o, flush=True)
    return st


def rovnake(v):
    tvrd("AjkaDesk %s beží" % v, bezi("AjkaDesk"))
    tvrd("ID ostalo", exe("AjkaDesk", "--get-id") == ID)
    t = toml("AjkaDesk")
    tvrd("server ho prijal", hodnota(t, "key_confirmed") == "true")
    tvrd("trvalé heslo ostalo", hodnota(t, "password") == PWD and hodnota(t, "salt") == SALT)
    tvrd("RustDesk je vypnutý, ale nainštalovaný", not bezi("RustDesk") and (PF / "RustDesk/RustDesk.exe").exists())
    tvrd("na ploche je iba AjkaDesk", (PLOCHA / "AjkaDesk.lnk").exists() and not (PLOCHA / "RustDesk.lnk").exists())


def snimky():
    """Skutočný vzhľad na kontrolu človekom: plocha, zoznam programov, okno."""
    ps = lambda x: run("powershell", "-NoProfile", "-Command", x, ok=False)
    v = W / "snimky"; v.mkdir()
    def fot(n):
        time.sleep(8)
        print("  snímka", n, ps("Add-Type -A System.Windows.Forms,System.Drawing; $r=[Windows.Forms.SystemInformation]::VirtualScreen; $b=New-Object Drawing.Bitmap $r.Width,$r.Height; "
              "[Drawing.Graphics]::FromImage($b).CopyFromScreen($r.Location,[Drawing.Point]::Empty,$r.Size); $b.Save('%s')" % (v / (n + ".png"))), flush=True)
    ps("Set-DisplayResolution -Width 1920 -Height 1080 -Force")
    # Všetky ikony pri hodinách naraz, nie schované pod šípkou.
    ps("Set-ItemProperty HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Explorer EnableAutoTray 0; Stop-Process -Name explorer -Force"); time.sleep(10)
    # Jazyk okna je v nastaveniach používateľa.
    c = Path(os.environ["APPDATA"]) / "AjkaDesk/config"; c.mkdir(parents=True, exist_ok=True)
    run("taskkill", "/F", "/IM", "AjkaDesk.exe", ok=False)
    (c / "AjkaDesk_local.toml").write_text("[options]\nlang = 'sk'\n", encoding="utf-8")
    run("sc", "start", "AjkaDesk", ok=False)
    ps("(New-Object -ComObject Shell.Application).MinimizeAll()"); fot("plocha")
    subprocess.Popen(["control.exe", "appwiz.cpl"]); fot("programy")
    subprocess.Popen([str(PF / "AjkaDesk/AjkaDesk.exe")]); time.sleep(15); fot("okno")


def zastav_v_okne(p):
    """To isté, čo spraví „Zastaviť službu“ v okne: služba sa zmaže a v nastaveniach ostane stop-service."""
    exe(p, "--option", "stop-service", "Y", ok=False); time.sleep(3)
    exe(p, "--uninstall-service", ok=False)
    run("sc", "stop", p, ok=False); time.sleep(3); run("sc", "delete", p, ok=False)
    run("taskkill", "/F", "/IM", p + ".exe", ok=False); time.sleep(2)
    c = NAST / p / "config" / (p + "2.toml")
    t = c.read_text(encoding="utf-8")
    if "stop-service" not in t: c.write_text(t.replace("[options]", "[options]\nstop-service = 'Y'"), encoding="utf-8")
    tvrd("služba %s je zmazaná" % p, "1060" in run("sc", "query", p, ok=False) and "stop-service" in c.read_text(encoding="utf-8"))


try:
    print("3b. službu vypol používateľ: bez povolenia sa nič nemení", flush=True)
    zastav_v_okne("RustDesk")
    hd.kv("zakaznici", "ano")
    vydaj("0.0.0-9", novsi)
    tvrd("čaká na povolenie", beh()["vysledok"] == "vypnuta" and not (PF / "AjkaDesk").exists() and "1060" in run("sc", "query", "RustDesk", ok=False))
    hd.prikaz("zapni", "SK-001")
    print("4. pokazený prvý AjkaDesk: RustDesk musí ostať", flush=True)
    zly = W / "zly.msi"; zly.write_bytes(b"toto nie je instalacka" * 1000)
    vydaj("0.0.1-1", zly)
    st = beh(ok=False)
    tvrd("vrátil sa aj s ikonou na ploche", st["vysledok"] == "vratene" and (PLOCHA / "RustDesk.lnk").exists())
    cakaj("RustDesk znova beží", lambda: bezi("RustDesk") and exe("RustDesk", "--get-id") == ID)
    zastav_v_okne("RustDesk"); hd.prikaz("zapni", "SK-001")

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
    zastav_v_okne("AjkaDesk")
    tvrd("vypnutú službu sám nezapne", beh()["vysledok"] == "vypnuta" and not bezi("AjkaDesk"))
    hd.prikaz("zapni", "SK-001")
    beh(ok=False); cakaj("AjkaDesk znova beží aj po zmazaní služby", lambda: bezi("AjkaDesk")); rovnake(v1)

    print("10. prístup technikov", flush=True)
    SL = "FDC AjkaDesk pristup"
    posl = lambda: PR["otazky"][-1]
    stav = lambda p, x: posl()["pristup"] == p and posl()["stav"] == x
    volba = lambda m: (re.findall(r"(?m)^%s\s*=\s*(.*)$" % m, toml("AjkaDesk", "2")) or [""])[0].strip("'\"")
    heslo = lambda: (re.findall(r"(?m)^password\s*=\s*(.*)$", toml("AjkaDesk")) or [""])[0].strip("'\"")
    tvrd("služba prístupu beží a nič nezmenila", bezi(SL) and heslo() == PWD and not volba("approve-mode"))
    # Priame spojenie iba na skúšku, aby sa dalo pripojiť z toho istého počítača.
    exe("AjkaDesk", "--option", "direct-server", "Y"); exe("AjkaDesk", "--option", "direct-access-port", "21200"); time.sleep(5)
    klienti = []
    def klient(h):
        klienti.append(subprocess.Popen([str(PF / "AjkaDesk/AjkaDesk.exe"), "--connect", "127.0.0.1:21200", "--password", h]))
    def nastav(p, h, s=120): PR["odpoved"] = {"povol": True, "nastav": {"pristup": p, "heslo": h, "plati_s": s}}
    def povolenie(rezim, kluc=W / "k"):
        """To, čo na skutočnom Macu robí mac/pristup.py."""
        PR["cislo"] = PR.get("cislo", int(time.time())) + 1
        m = json.dumps({"schema": 1, "cislo": PR["cislo"], "do": PR["cislo"] + 86400, "pocitace": {hashlib.sha256(("pristup|" + pc["id"]).encode()).hexdigest()[:32]: rezim}}).encode()
        (W / "pm").write_bytes(b"AjkaDesk pristup v1\n" + m); run("openssl", "dgst", "-sha256", "-sign", kluc, "-out", W / "pp", W / "pm")
        return {"m": base64.b64encode(m).decode(), "p": base64.b64encode((W / "pp").read_bytes()).decode()}
    PR["zapnuty"] = True; PR["odpoved"] = {"povol": True}
    run("sc", "stop", SL); cakaj("služba prístupu stojí", lambda: "STOPPED" in run("sc", "query", SL)); run("sc", "start", SL)
    cakaj("bez povolenia z Macu to odmietol", lambda: "povolenie" in posl()["text"])
    run("openssl", "genrsa", "-out", W / "cudzi", "3072"); PR["odpoved"] = {"povolenie": povolenie(0, W / "cudzi"), "povol": True, "nastav": {"pristup": "p0", "heslo": "X" * 24, "plati_s": 60}}
    cakaj("povolenie s cudzím podpisom neprešlo", lambda: stav("p0", "chyba"))
    tvrd("nič sa nezapľo a trvalé heslo ostalo", not posl()["povoleny"] and posl()["cislo"] == 0 and heslo() == PWD and not volba("approve-mode"))
    PR["odpoved"] = {"povolenie": povolenie(0), "povol": True}
    cakaj("prístup zapnutý, trvalé heslo neplatí", lambda: posl()["povoleny"] and posl()["heslo"] == "ziadne" and heslo() == "" and volba("approve-mode") == "password" and bezi("AjkaDesk"))
    J1, J2, J3 = ("Jednorazove%dHesloNaSkusku" % i for i in (1, 2, 3))
    nastav("p1", J1, 20); cakaj("heslo je nastavené", lambda: stav("p1", "nastavene") and heslo())
    cakaj("bez pripojenia vypršalo", lambda: stav("p1", "vyprsane") and heslo() == "", 40)
    nastav("p2", J2); cakaj("druhé heslo", lambda: stav("p2", "nastavene"))
    klient(J1); time.sleep(20)
    tvrd("staré heslo nepustí", stav("p2", "nastavene") and not PR["udalosti"])
    run("taskkill", "/F", "/T", "/PID", klienti[-1].pid, ok=False)
    klient(J2)
    cakaj("technik je pripojený a heslo zrušené", lambda: stav("p2", "pripojene") and heslo() == "", 60)
    time.sleep(40); tvrd("spojenie trvá aj po zrušení hesla", stav("p2", "pripojene") and [u["druh"] for u in PR["udalosti"]] == ["zaciatok"])
    PR["odpoved"] = {"odpoj": True}
    cakaj("odpojenie", lambda: stav("p2", "zrusene"), 90); PR["odpoved"] = {}
    cakaj("AjkaDesk po odpojení beží", lambda: bezi("AjkaDesk")); run("taskkill", "/F", "/PID", klienti[-1].pid, ok=False)
    tvrd("koniec spojenia je v zázname", [u["druh"] for u in PR["udalosti"]] == ["zaciatok", "koniec"])
    nastav("p3", J3); cakaj("tretie heslo", lambda: stav("p3", "nastavene"))
    PR["odpoved"] = {}
    # Tvrdý pád strážcu s platným heslom.
    run("powershell", "-NoProfile", "-Command", "Stop-Process -Force -Id (Get-CimInstance Win32_Service -Filter \"Name='%s'\").ProcessId" % SL)
    cakaj("po páde služba zvyšné heslo zrušila", lambda: stav("p3", "vyprsane") and heslo() == "", 60)
    PR["odpoved"] = {"povol": False}
    cakaj("vypnutie vrátilo pôvodné nastavenia", lambda: not posl()["povoleny"] and heslo() == PWD and not volba("approve-mode") and not volba("api-server"))
    cakaj("AjkaDesk beží", lambda: bezi("AjkaDesk") and hodnota(toml("AjkaDesk"), "key_confirmed") == "true"); rovnake(v1)
    vsetko = b"".join(p.read_bytes() for p in list(DIR.glob("*.txt")) + list(DIR.glob("*.json")))
    tvrd("heslo nie je v zázname ani v súboroch strážcu", not any(x.encode() in vsetko for x in (J1, J2, J3)))

    print("11. trvalé heslo samo nezmizne ani pri TeamVieweri", flush=True)
    w = W / "tv.exe"; shutil.copy(strazca, w)
    run("sc", "create", "TeamViewer", "binPath=", '"%s" --sluzba' % w); shutil.copy(DIR / "nastavenie.json", W / "nastavenie.json"); run("sc", "start", "TeamViewer")
    tvrd("náhradná služba beží", bezi("TeamViewer"))
    beh(); tvrd("bez zapnutého prístupu heslo ostalo", heslo() == PWD)
    run("sc", "stop", "TeamViewer", ok=False); run("sc", "delete", "TeamViewer", ok=False)

    print("12. súhlas na obrazovke, nariaďuje ho povolenie z Macu, nie HelpDesk", flush=True)
    PR["odpoved"] = {"povolenie": povolenie(1), "povol": True}; cakaj("nové povolenie prijaté", lambda: posl()["cislo"] == PR["cislo"]); cakaj("prístup zapnutý", lambda: posl()["povoleny"] and posl()["heslo"] == "ziadne")
    PR["odpoved"]["nastav"] = {"pristup": "p4", "heslo": J1, "plati_s": 60}
    time.sleep(12); tvrd("kým nikto neodpovie, heslo nie je", heslo() == "")
    cakaj("bez odpovede sa nepripojí", lambda: stav("p4", "chyba") and heslo() == "", 90); print("  dôvod:", posl()["text"], flush=True)
    PR["odpoved"]["nastav"] = {"pristup": "p5", "heslo": J2, "plati_s": 60, "suhlas": "Skúšobný technik"}
    print("  ťuknutie na Áno:", run("powershell", "-NoProfile", "-Command", """
Add-Type @'
using System; using System.Runtime.InteropServices;
public class O { [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern IntPtr FindWindow(string c, string n);
[DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l); }
'@
for ($i=0; $i -lt 30; $i++) { $h=[O]::FindWindow('#32770', 'AjkaDesk: ' + 'vzdialen' + [char]0xE9 + ' pripojenie'); if ($h -ne 0) { [O]::PostMessage($h, 0x111, [IntPtr]6, [IntPtr]0); break }; Start-Sleep 1 }; $i""", ok=False), flush=True)
    cakaj("odpoveď prišla", lambda: posl()["pristup"] == "p5" and posl()["stav"] in ("nastavene", "chyba"), 90)
    print("  výsledok po ťuknutí:", posl()["stav"], posl()["text"], flush=True)
    PR["odpoved"] = {"povolenie": povolenie(2), "povol": True}       # HelpDesk chce ďalej zapnuté, zákaz z Macu má prednosť
    cakaj("zákaz z Macu prístup vypol", lambda: not posl()["povoleny"] and heslo() == PWD); PR["odpoved"] = {}

    print("13. nový kľúč počítača", flush=True)
    pc["kluc"] = "08" * 32; PK = hm(A.odvod(pc["kluc"]), "pristup-v1"); n = len(PR["otazky"]); s0 = (DIR / "stav.json").read_bytes()
    time.sleep(8); tvrd("so starým kľúčom sa neprihlási", len(PR["otazky"]) <= n + 1); n = len(PR["otazky"])
    (W / "n.json").write_text(json.dumps({"helpdesk": "http://127.0.0.1:17462", "id": pc["id"], "kluc": A.odvod(pc["kluc"]).hex(), "server": "127.0.0.1"}))
    tvrd("opakovaná inštalácia pri bežiacej službe", run(strazca, "--instaluj", W / "n.json") == "ok" and (DIR / "stav.json").read_bytes() == s0)
    cakaj("služba si nový kľúč prevzala sama", lambda: len(PR["otazky"]) > n)
    tvrd("strážca funguje a prechod sa neopakoval", beh()["vysledok"] == "ok"); rovnake(v1)

    print("14. ručný návrat na RustDesk", flush=True)
    S = DIR / "AjkaDesk-strazca.exe"
    print("  ", run(S, "--navrat-rustdesk"))
    cakaj("RustDesk beží s pôvodným ID aj heslom", lambda: bezi("RustDesk") and exe("RustDesk", "--get-id") == ID and hodnota(toml("RustDesk"), "password") == PWD)
    tvrd("AjkaDesk nebeží a ikona je späť", not bezi("AjkaDesk") and (PLOCHA / "RustDesk.lnk").exists() and not (PLOCHA / "AjkaDesk.lnk").exists())
    tvrd("strážca je vypnutý", "FDC AjkaDesk strazca" not in run("schtasks", "/Query", "/TN", "FDC AjkaDesk strazca", ok=False) and not bezi(SL))
    tvrd("DesktopInfo ho nenainštaluje znova", subprocess.run([str(strazca), "--instaluj", str(W / "n.json")], capture_output=True).returncode == 3)
    run(S, "--povol-znova"); tvrd("po povolení áno", run(strazca, "--instaluj", W / "n.json") == "ok")
    hd.kv("navrat_z", ""); hd.q("UPDATE verzie SET stav='ide' WHERE verzia=?", v2); hd.q("UPDATE verzie SET stav='nahradena' WHERE verzia<>?", v2)
    tvrd("prechod prejde znova", beh()["vysledok"] == "aktualizovane"); rovnake(v2)
    def naRustDesku(co): cakaj(co + ": RustDesk beží s pôvodným ID aj heslom", lambda: bezi("RustDesk") and not bezi("AjkaDesk") and exe("RustDesk", "--get-id") == ID and hodnota(toml("RustDesk"), "password") == PWD)
    def znova():
        run(S, "--povol-znova"); hd.kv("stop", ""); hd.q("UPDATE verzie SET stav='ide' WHERE verzia=?", v2)
    def pocas(f):
        """Spustí strážcu a f zavolá, keď je výmena rozrobená a beží inštalácia."""
        k0 = time.time(); run("schtasks", "/Run", "/TN", "FDC AjkaDesk strazca")
        while time.time() - k0 < 180:
            try:
                if json.loads((DIR / "stav.json").read_text(encoding="utf-8")).get("prebieha") == v2 and (PF / "AjkaDesk").exists(): f(); return
            except (OSError, ValueError): pass
            time.sleep(0.2)
        raise SystemExit("⛔ výmena sa nezačala")

    print("15. antivírus zmaže AjkaDesk", flush=True)
    run("sc", "stop", "AjkaDesk", ok=False); time.sleep(3); run("taskkill", "/F", "/IM", "AjkaDesk.exe", ok=False); time.sleep(2)
    (PF / "AjkaDesk/AjkaDesk.exe").unlink()
    tvrd("najprv iba hlási", beh(ok=False)["vysledok"] == "nebezi")
    tvrd("potom sa vráti", beh(ok=False)["vysledok"] == "vratene"); naRustDesku("po zmazaní")

    print("16. výpadky spojenia", flush=True)
    procesy[0].kill(); procesy[0].wait(); znova()
    tvrd("bez servera sa výmena nezačne", beh(ok=False)["vysledok"] == "odlozene" and bezi("RustDesk") and not (PF / "AjkaDesk/AjkaDesk.exe").exists())
    procesy[0] = server("hbbs.exe"); time.sleep(5)
    for c in DIR.glob("*.msi"): c.unlink()
    PR["vypadok"] = True; znova()
    tvrd("prerušené sťahovanie nič nezmení", beh(ok=False)["vysledok"] == "stiahnutie" and bezi("RustDesk") and not list(DIR.glob("*.msi")))
    PR["vypadok"] = False; znova()
    pocas(procesy[0].kill)
    while "Running" in run("powershell", "-NoProfile", "-Command", "(Get-ScheduledTask 'FDC AjkaDesk strazca').State"): time.sleep(5)
    st = json.loads((DIR / "stav.json").read_text(encoding="utf-8")); print("  stav:", st["vysledok"], st.get("text"), flush=True)
    procesy[0] = server("hbbs.exe")
    tvrd("server vypadol počas výmeny: vrátil sa", st["vysledok"] == "vratene"); naRustDesku("po výpadku servera")

    print("17. výpadok prúdu počas inštalácie", flush=True)
    znova(); time.sleep(5)
    pocas(lambda: [run("taskkill", "/F", "/IM", x, ok=False) for x in ("AjkaDesk-strazca.exe", "msiexec.exe")])
    time.sleep(5); print("  po výpadku: AjkaDesk %s, RustDesk %s, prebieha %s" % (bezi("AjkaDesk"), bezi("RustDesk"), json.loads((DIR / "stav.json").read_text(encoding="utf-8")).get("prebieha")), flush=True)
    st = beh(ok=False)
    tvrd("ďalší beh výmenu dokončil alebo vrátil", not st.get("prebieha") and (bezi("AjkaDesk") or bezi("RustDesk")))
    if st["vysledok"] != "aktualizovane" and not bezi("AjkaDesk"): naRustDesku("po výpadku prúdu"); znova(); beh()
    rovnake(v2)
    print("✅ všetko prešlo", flush=True)
    try:
        snimky()
    except (Exception, SystemExit) as e:
        print("snímky sa nepodarili:", e, flush=True)
finally:
    z = DIR / "zaznam.txt"
    if z.exists(): print(z.read_text(encoding="utf-8"))
    for p in procesy: p.kill()
