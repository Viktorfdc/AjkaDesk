"""Zo zdrojového kódu RustDesku spraví AjkaDesk.
python3 uprav.py PRIECINOK_RUSTDESK
Každá zmena musí sedieť presne toľkokrát, koľko čakáme. Keď RustDesk niečo prepíše, skript skončí chybou,
zostavenie sa zastaví a na počítačoch ostane posledná dobrá verzia."""
import argparse, base64, json, re, shutil, subprocess, sys
from pathlib import Path

TU = Path(__file__).resolve().parent


class Nesedi(Exception):
    pass


def zamen(koren, subor, stare, nove, krat=1):
    c = koren / subor
    t = c.read_bytes().decode("utf-8")
    if "\r\n" in t:                          # git na Windowse dáva konce riadkov CRLF, necháme ich tak
        stare, nove = stare.replace("\n", "\r\n"), nove.replace("\n", "\r\n")
    if t.count(stare) != krat:
        raise Nesedi("%s: čakám %d×, našiel som %d×: %s" % (subor, krat, t.count(stare), stare[:90]))
    c.write_bytes(t.replace(stare, nove).encode("utf-8"))


def uprav(koren, n):
    nazov, server, kluc, vyrobca = n["nazov"], n["server"], n["kluc_servera"], n["vyrobca"]
    if not re.fullmatch(r"[A-Za-z][A-Za-z0-9]{2,20}", nazov) or not re.fullmatch(r"[a-z0-9.-]+", server):
        raise Nesedi("nastavenie.json: zlý názov alebo server")
    try:
        ok = len(base64.b64decode(kluc, validate=True)) == 32
    except ValueError:
        ok = False
    if not ok:
        raise Nesedi("nastavenie.json: chýba verejný kľúč servera (kluc_servera, obsah id_ed25519.pub)")
    if not re.fullmatch(r"[A-Za-z0-9 .-]+", vyrobca) or not re.fullmatch(r"https://github\.com/[\w.-]+/[\w.-]+", n["zdrojovy_kod"]):
        raise Nesedi("nastavenie.json: zlý výrobca alebo odkaz")
    cfg = "libs/hbb_common/src/config.rs"
    zamen(koren, cfg, 'APP_NAME: RwLock<String> = RwLock::new("RustDesk".to_owned())', 'APP_NAME: RwLock<String> = RwLock::new("%s".to_owned())' % nazov)
    zamen(koren, cfg, 'RENDEZVOUS_SERVERS: &[&str] = &["rs-ny.rustdesk.com"]', 'RENDEZVOUS_SERVERS: &[&str] = &["%s"]' % server)
    zamen(koren, cfg, 'RS_PUB_KEY: &str = "OeVuKk5nlHiXp+APNn0Y3pC1Iwpwn44JGqrQCsWqmBw="', 'RS_PUB_KEY: &str = "%s"' % kluc)
    zamen(koren, cfg, "pub static ref DEFAULT_SETTINGS: RwLock<HashMap<String, String>> = Default::default();",
          'pub static ref DEFAULT_SETTINGS: RwLock<HashMap<String, String>> = RwLock::new(HashMap::from([("custom-rendezvous-server".to_owned(), "%s".to_owned()), ("key".to_owned(), "%s".to_owned())]));' % (server, kluc))
    # Oficiálna aktualizácia by nainštalovala obyčajný RustDesk, o aktualizácie sa stará strážca.
    zamen(koren, "src/updater.rs", "fn check_update(manually: bool) -> ResultType<()> {\n",
          "fn check_update(manually: bool) -> ResultType<()> {\n    if crate::is_custom_client() {\n        return Ok(());\n    }\n")
    zamen(koren, "src/common.rs", "pub async fn do_check_software_update() -> hbb_common::ResultType<()> {\n",
          "pub async fn do_check_software_update() -> hbb_common::ResultType<()> {\n    if is_custom_client() {\n        return Ok(());\n    }\n")
    # Pôvod programu ostáva viditeľný, odkaz vedie na zdrojový kód (AGPL).
    d = "flutter/lib/common.dart"
    zamen(koren, d, "launchUrl(Uri.parse('https://rustdesk.com'));", "launchUrl(Uri.parse('%s'));" % n["zdrojovy_kod"])
    zamen(koren, "src/lang/sk.rs", '"Poháňané aplikáciou RustDesk"', '"Vychádza z RustDesk (AGPL), zdrojový kód"')
    zamen(koren, "src/lang/en.rs", '("powered_by_me", "Powered by RustDesk")', '("powered_by_me", "Based on RustDesk (AGPL), source code")')
    f = n["farba_prvkov"].upper()
    if not re.fullmatch(r"[0-9A-F]{6}", f) or not re.fullmatch(r"[0-9A-Fa-f]{6}", n["farba"]):
        raise Nesedi("nastavenie.json: zlá farba")
    for s in ("accent = Color(0xFF0071FF)", "accent50 = Color(0x770071FF)", "accent80 = Color(0xAA0071FF)", "idColor = Color(0xFF00B6F0)", "button = Color(0xFF2C8CFF)"):
        zamen(koren, d, s, re.sub(r"0x(..).{6}", lambda m: "0x" + m[1] + f, s))
    zamen(koren, d, "return Color(0xFF2C8CFF);", "return Color(0xFF%s);" % f)
    zamen(koren, d, "  return Image.asset('assets/icon.png',\n", "  return Image.asset('assets/icon.png',\n      filterQuality: FilterQuality.medium,\n")
    zamen(koren, "flutter/lib/desktop/pages/desktop_setting_page.dart", "Color(0xFF2c8cff)", "Color(0xFF%s)" % f)
    zamen(koren, "flutter/lib/desktop/pages/server_page.dart", "Color(0xff0071ff)", "Color(0xff%s)" % f.lower())
    zamen(koren, "flutter/lib/desktop/widgets/tabbar_widget.dart", '"RustDesk",', '"%s",' % nazov)
    # Údaje v súboroch Windows. Autorské práva pôvodného autora sa nemenia.
    rc = "flutter/windows/runner/Runner.rc"
    zamen(koren, rc, 'VALUE "CompanyName", "Purslane Tech Pte. Ltd."', 'VALUE "CompanyName", "%s"' % vyrobca)
    zamen(koren, rc, 'VALUE "FileDescription", "RustDesk Remote Desktop"', 'VALUE "FileDescription", "%s"' % nazov)
    zamen(koren, rc, 'VALUE "ProductName", "RustDesk"', 'VALUE "ProductName", "%s"' % nazov)
    zamen(koren, rc, 'VALUE "OriginalFilename", "rustdesk.exe"', 'VALUE "OriginalFilename", "%s.exe"' % nazov)
    for c in ("Cargo.toml", "libs/portable/Cargo.toml"):
        zamen(koren, c, 'ProductName = "RustDesk"', 'ProductName = "%s"' % nazov)
        zamen(koren, c, 'FileDescription = "RustDesk Remote Desktop"', 'FileDescription = "%s"' % nazov)
    # Obrázky
    ik = koren / "ajkadesk-ikony"
    subprocess.run([sys.executable, str(TU / "ikony.py"), str(TU / "obrazky/ajka.jpg"), str(ik), n["farba"]], check=True)
    for z, kam in {"icon.ico": ("res/icon.ico", "flutter/windows/runner/resources/app_icon.ico"), "tray-icon.ico": ("res/tray-icon.ico",),
                   "32.png": ("res/32x32.png",), "64.png": ("res/64x64.png",), "128.png": ("res/128x128.png",), "256.png": ("res/128x128@2x.png",)}.items():
        for k in kam:
            if not (koren / k).is_file():
                raise Nesedi("chýba " + k)
            shutil.copy(ik / z, koren / k)
    for z in ("icon.png", "logo.png", "icon.ico", "icon.svg"):
        shutil.copy(ik / z, koren / "flutter/assets" / z)
    shutil.rmtree(ik)


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("koren", type=Path)
    a = p.parse_args()
    try:
        uprav(a.koren, json.loads((TU.parent / "nastavenie.json").read_text(encoding="utf-8")))
    except Nesedi as e:
        sys.exit("⛔ " + str(e))
    print("✅ upravené")
