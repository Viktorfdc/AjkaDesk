# AjkaDesk: rozhranie pre DesktopInfo a HelpDesk

Prístup technikov (`POST /ad?op=pristup`) je zvlášť, strážca ho bez `"povol": true` a bez platného povolenia podpísaného na Macu nezapne a nič nemení. Povolenie je v časti „Povolenie prístupu“.

Stav 29. 12. 2026: strážca aj časť pre HelpDesk sú vyskúšané na vymyslených údajoch. Prechod, aktualizácia a návrat prešli na dočasnom Windowse na GitHube. Na skutočnom počítači ani na FDCS2 zatiaľ nebežali. SHA-256 príde s prvým podpísaným vydaním.

## Čo kto robí
- **GitHub** zostaví AjkaDesk z oficiálneho vydania RustDesku. Podpisový kľúč nemá.
- **Mac** overí pôvod a podpíše manifest. To je jediný krok človeka pri novej verzii.
- **HelpDesk** overí podpis a pustí verziu postupne: skúšobný počítač, 3 počítače, desatina, všetky. Pri chybe zastaví.
- **Strážca** (`AjkaDesk-strazca.exe`) na počítači urobí prechod z RustDesku, aktualizáciu, kontrolu a návrat.
- **DesktopInfo** strážcu iba nainštaluje a zobrazuje ID.

## DesktopInfo
1. Stiahne `AjkaDesk-strazca.exe` iba z HelpDesku (`GET /ad/<sha256>`) a overí SHA-256 zapísaný v podpísanom DesktopInfo. Strážca sa potom aktualizuje sám, takže tento odtlačok sa v DesktopInfo meniť nemusí. Stará verzia sa po inštalácii vymení za novú.
2. Do priečinka, kam píšu iba správcovia, zapíše `nastavenie.json` a po inštalácii ho zmaže:
   `{"helpdesk":"http://fdcs2.ddns.net:17462","id":"<ID počítača z HelpDesku, 32 hex>","kluc":"<hex>","server":"fdcs2.ddns.net"}`
   `kluc = hex(HMAC-SHA256(kľúč počítača ako 32 bajtov, "ajkadesk"))`. Pôvodný kľúč počítača strážca nedostane.
3. Ako správca alebo SYSTEM spustí `AjkaDesk-strazca.exe --instaluj <cesta k nastavenie.json>`. Okno neukáže nič. Opakovanie nevadí, iba prepíše nastavenie, prechod sa nezopakuje. Po každej výmene kľúča počítača ho treba zavolať s novým kľúčom, bežiaca služba si ho prevezme sama.

| Príkaz | Návratový kód |
|---|---|
| `--instaluj SUBOR` | 0 = nainštalovaný, vypíše `ok`. 1 = chyba, text je na chybovom výstupe (nie je správca, zlé nastavenie, procesor ARM, starý Windows). 2 = chýba príkaz. 3 = človek tu ručne vrátil RustDesk, nič sa nemení a netreba to skúšať znova |
| `--beh` | 0 = v poriadku alebo odložené, 1 = chyba, podrobnosti v `zaznam.txt`. Spúšťa ho naplánovaná úloha |
| `--stav` | 0 a jeden riadok JSON (`verzia`, `vysledok`, `text`), iba ako správca |
| `--odinstaluj` | 0 = úloha a služba prístupu zrušené, AjkaDesk ostáva |
| `--navrat-rustdesk` | 0 = RustDesk znova beží, AjkaDesk je preč a strážca vypnutý. Ide to, kým je RustDesk iba odložený, teda 14 dní |
| `--povol-znova` | 0 = ručný návrat už neplatí, strážca sa smie znova nainštalovať |
| `--sluzba` | spúšťa Windows, služba „FDC AjkaDesk pristup“ |

- Inštaluje sa do `C:\Program Files\FDC AjkaDesk`, čítať ho smie iba SYSTEM a správcovia. Úloha „FDC AjkaDesk strazca“ beží pod SYSTEM každú hodinu a 5 minút po štarte.
- `--instaluj` sám AjkaDesk nenainštaluje. Urobí to prvý beh po tom, čo HelpDesk počítaču verziu pridelí. Dovtedy ostáva RustDesk.
- DesktopInfo nesmie RustDesk vypínať, odinštalovať ani znova inštalovať, keď je nainštalovaný strážca. Inak by sa pobili.
- Nový počítač bez RustDesku: DesktopInfo nainštaluje RustDesk ako doteraz a strážcu. Tak má počítač prístup hneď a prechod prebehne sám.

**AjkaDesk po prechode:** `C:\Program Files\AjkaDesk\AjkaDesk.exe`, služba `AjkaDesk`, nastavenia `C:\Windows\ServiceProfiles\LocalService\AppData\Roaming\AjkaDesk\config\AjkaDesk.toml` a `AjkaDesk2.toml`. `--get-id` a `--option` fungujú ako v RustDesku. Starý RustDesk ostane 14 dní nainštalovaný so službou „zakázané“, potom ho strážca odinštaluje. ID preto čítaj najprv z AjkaDesku, keď beží jeho služba, inak z RustDesku.

**Zastavená služba RustDesku:** keď niekto v okne RustDesku klikne na „Zastaviť službu“, RustDesk službu zmaže a zapíše si `stop-service`. Mohol to byť zámer, preto strážca vzdialený prístup sám nezapne. Nič nezmení, hlási `vypnuta` a HelpDesk pošle správu s tlačidlom Zapnúť (`zapni KÓD:verzia`). Po povolení prenesie ID aj heslo, AjkaDesk nainštaluje a službu zapne. RustDesk vypne a skryje jeho ikony na ploche a v ponuke Štart, odinštaluje ho až po 14 dňoch. Pri návrate RustDesk spustí. To isté platí, keď niekto vypne službu AjkaDesku alebo ju zakáže vo Windowse. Povolenie platí na jedno zapnutie. Obyčajný pád služby strážca opraví sám.

**RustDesk inej firmy:** strážca porovná `custom-rendezvous-server` v `RustDesk2.toml` služby so `server` z nastavenia. Keď je iný alebo prázdny, nič nemení a hlási `cudzi`. Počítač dostane AjkaDesk iba vtedy, keď RustDesk nemá vôbec alebo má náš server.

## HelpDesk
Hotový modul je `helpdesk/ajkadesk.py` (iba štandardný Python). Pripojenie:

- `a = AjkaDesk(DATA/"ajkadesk", [hlavny_pem, zalozny_pem], pocitace, posli)`; `pocitace()` vráti `[{"id","kod","nazov","kluc","kluc_stary","server","zakaz"}]` aktívnych počítačov (server dostane AjkaDesk iba po `a.prikaz("server", KÓD)`, `zakaz` nikdy, `kluc_stary` platí, kým sa počítač neozve novým), `posli(text, [(nápis, príkaz)])` pošle správu do FDC – HelpDesk.
- `POST /ad?op=plan`: `kod, telo, podpis = a.odpoved(X-Fdc-Kto, X-Fdc-Cas, X-Fdc-Podpis, telo)`, podpis vrátiť v hlavičke `X-Fdc-Podpis`.
- `GET /ad/<sha256>`: súbor z `a.subor(sha)`, inak 404. Použiť rovnaké obmedzenie naraz stiahnutí ako pri `/s/`.
- Nový podpísaný balík z Macu: `a.prijmi_vydanie(manifest, podpis)`, potom vo vlákne `a.stiahni()`. Balík má príponu `.ajkadesk` a príde do priečinka `nove`. Tvar: `FDCAJKADESK1\n` + podpis v base64 + `\n` + manifest.
- Raz za minútu `a.tik()`. Raz denne `a.strazi(verzia, čas_vydania)` podľa najnovšieho vydania RustDesku na GitHube.
- Tlačidlá a príkazy: `a.prikaz("zastav" | "pokracuj" | "navrat" | "povol" | "dalej" | "stav")`, `/ajkadesk skusobny KÓD` je `a.prikaz("skusobny", KÓD)`, `/ajkadesk zapni KÓD` je `a.prikaz("zapni", KÓD)`. Prijať iba od Viktora. Tlačidlá nesú aj verziu (`zastav:1.5.6-1`), celý text treba vrátiť do `prikaz`. Tlačidlo pri staršej správe vie rozosielanie iba zastaviť.
- Zastaviť a Vrátiť všade platia na všetky verzie, kým človek nedá Pokračovať alebo nepodpíše novú.

**Človek pri novej verzii v HelpDesku neťuká.** Súhlasom je podpis na Macu. Iba pri prvej verzii sa HelpDesk po skúške opýta, či smie ísť k zákazníkom. Tlačidlo Zastaviť je pri každej správe.

### Otázka a odpoveď
Podpis otázky: `hex(HMAC(kľúč, "plan|"+id+"|"+čas+"|"+hex(SHA256(telo))))`. Podpis odpovede: `hex(HMAC(kľúč, "odpoved|"+podpis otázky+"|"+hex(SHA256(telo))))`. Kľúč je ten odvodený.

Strážca pošle: `{"verzia","vysledok","text","rustdesk","strazca","zla","predosla","windows"}`, dostane `{"manifest": base64, "podpis": base64, "navrat_z": "1.5.6-1", "zapni": true}`. `zapni` platí od povolenia, kým počítač nenahlási, že služba beží. Chýbajúce znamená nie.

- Prázdny `manifest` = nič nové alebo zastavené. Zastavenie teda platí najneskôr pri ďalšom behu, do hodiny. Rozbehnutú výmenu strážca dokončí alebo vráti.
- `navrat_z`: kto má práve túto verziu, vráti sa na svoju predošlú, pri prvej verzii na RustDesk.
- Inštalačku aj nového strážcu berie počítač iba z HelpDesku (`GET /ad/<sha256>`), GitHub nepozná. Podpis manifestu a odtlačok súboru overí znova sám. Z GitHubu sťahuje iba HelpDesk.
- Bez platnej odpovede sa nič nemení, strážca iba drží službu AjkaDesk spustenú.

| `vysledok` | Význam |
|---|---|
| `ok`, `aktualizovane`, `opravene` | beží; práve aktualizovaný; služba nebežala a strážca ju spustil |
| `odlozene` | niekto je pripojený, server nie je dostupný alebo program nevrátil ID, skúsi sa o hodinu |
| `stiahnutie` | súbor sa nedá stiahnuť alebo ho zmazal antivírus |
| `vratene`, `zlyhala` | verzia `zla` neprešla a počítač je na predošlom stave; po dvoch pokusoch ju už neskúša |
| `navrat_zlyhal` | nepodarila sa ani výmena, ani návrat, treba sa pozrieť |
| `vypnuta` | službu vypol používateľ, čaká sa na povolenie, počítač zatiaľ nedostane ani novú verziu |
| `nebezi` | AjkaDesk nebeží a nejde spustiť. Druhýkrát za sebou sa strážca vráti na RustDesk, ak je ešte odložený |
| `cudzi`, `caka` | RustDesk inej firmy; ešte nemá pridelenú verziu |

`rustdesk`: `ziadny`, `nas`, `cudzi`, `vypnuty`.

## Podpísaný manifest
`{"schema":1,"verzia":"1.5.5-1","commit":"…","msi":{"meno","velkost","sha256"},"strazca":{"meno","velkost","sha256"},"povod":"https://github.com/Viktorfdc/AjkaDesk/releases/download/v1.5.5-1/","zrus_kluce":[]}`

Podpis je RSA 3072, PKCS#1 v1.5, SHA-256 nad `"AjkaDesk manifest v1\n"` + presné bajty manifestu. Pokrýva teda názov programu aj číslo verzie. Počítač prijme iba platný podpis a verziu, ktorá nie je staršia ako najvyššia, ktorú už mal.

## Povolenie prístupu
Kto ovládne HelpDesk, nesmie sa tým dostať na počítače zákazníkov. Preto počítač na pripájanie technikov povoľuje človek na Macu (`mac/pristup.py`) rovnakým kľúčom, akým sa podpisujú verzie.

- Podpísaný text je `"AjkaDesk pristup v1\n"` + JSON `{"schema":1,"cislo":čas podpisu,"do":koniec platnosti,"pocitace":{odtlačok:režim}}`. Podpis RSA PKCS#1 v1.5 so SHA-256. Platnosť je najviac 400 dní.
- `odtlačok` = prvých 32 znakov hex zo `SHA256("pristup|" + id počítača)`. Počítač sa zo zoznamu o iných nič nedozvie.
- Režim: 0 = bez otázky, 1 = pred každým pripojením sa opýtať človeka pri počítači, 2 = zákaz.
- HelpDesk ho posiela v odpovedi na `op=pristup` ako `"povolenie":{"m":base64,"p":base64}`, kým strážca v `cislo` nehlási rovnaké číslo.
- Strážca prijme iba vyššie `cislo`, než má. Bez platného povolenia prístup nezapne ani nenastaví heslo. Pri zákaze ukončí aj bežiace spojenie, pri zákaze a po uplynutí platnosti prístup vypne.
- Otázku na obrazovke pri režime 1 HelpDesk vynechať nevie, pri režime 0 ju smie pridať.
- Čo to nerieši: na počítači s režimom 0 by ten, kto ovládne HelpDesk, spojenie nadviazať vedel.
