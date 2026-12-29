# AjkaDesk

AjkaDesk je [RustDesk](https://github.com/rustdesk/rustdesk) s názvom, obrázkom a serverom firmy FDC. Vychádza z oficiálnych vydaní RustDesku a šíri sa pod rovnakou licenciou AGPL-3.0. S autormi RustDesku nie je nijako spojený.

**Zdrojový kód vydania** tvorí tento commit a oficiálne vydanie RustDesku s rovnakým číslom. Zostavenie: `.github/workflows/zostav.yml`. Úpravy: `uprava/uprav.py`.

| Priečinok | Čo tam je |
|---|---|
| `uprava/` | zmeny oproti RustDesku, ikony, výber vydania |
| `strazca/` | program na počítači: prechod z RustDesku, aktualizácia, kontrola, návrat, jednorazové heslo pre technika (predvolene vypnuté) |
| `helpdesk/` | postupné rozosielanie a správy |
| `mac/` | vytvorenie kľúčov, overenie pôvodu a podpis verzie (`podpis.py`), povolenie pripájania technikov na konkrétne počítače (`pristup.py`) |
| `skuska/` | skúška celého prechodu na dočasnom Windowse pred každým vydaním |
| `ROZHRANIE.md` | popis pre DesktopInfo a HelpDesk |
| `KLUCE.md` | záloha a obnova podpisových kľúčov |

## Ako vznikne nová verzia
1. GitHub každý deň pozrie, či má RustDesk nové vydanie staršie ako 3 dni. Upraví ho, zostaví a na čistom Windowse vyskúša prechod, aktualizáciu aj návrat. Keď čokoľvek nesedí, vydanie nevznikne a počítače ostanú na poslednej dobrej verzii.
2. Mac overí, že súbory vznikli zo schváleného commitu a z oficiálneho RustDesku. Človek spustí jeden príkaz a zadá heslo ku kľúču a potom heslo k serveru, ktorým sa podpísaný balík odošle HelpDesku.
3. HelpDesk pustí verziu postupne a napíše, keď je hotovo alebo sa niečo pokazí.

## Čo sa stane, keď niekto ovládne
- **náš GitHub**: vie zmeniť kód aj súbory, ale nevie ich podpísať. Mac iný commit odmietne, počítače nepodpísaný súbor neprijmú.
- **HelpDesk**: program vie rozoslať iba podpísaný, prípadne aktualizácie zdržať alebo vrátiť. Vie však na počítači so strážcom zapnúť prístup technikov a nastaviť jednorazové heslo, teda sa naň pripojiť. HelpDesk preto treba chrániť rovnako ako Mac.
- **Mac a heslo ku kľúču**: vie podpísať čokoľvek. Preto má kľúč heslo a existuje záložný kľúč, ktorým sa hlavný zruší.
- **samotný RustDesk**: škodlivé oficiálne vydanie by prešlo aj k nám. Zmierňuje to trojdňové čakanie a postupné rozosielanie, úplne sa tomu zabrániť nedá.
