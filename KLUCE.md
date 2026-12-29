# Podpisové kľúče

Kto má kľúč aj heslo, môže poslať program na všetky počítače. Heslá sa nikdy nepíšu do chatu, e-mailu ani do súboru vedľa kľúča.

| Súbor v `~/FDC-podpis` | Kde má byť |
|---|---|
| `ajkadesk-hlavny.key` | Mac a zašifrovaná záloha na Google |
| `ajkadesk-zalozny.key` | iba zašifrovaná záloha na Google, z Macu ho po overení zálohy zmaž |
| `ajkadesk-*.pem` | verejné, tajné nie sú |
| `ajkadesk-schvaleny-commit.txt` | Mac |

**Vytvorenie, raz:** `bash mac/kluce.sh`. Heslá k obom kľúčom majú byť rôzne a zapísané na papieri.

**Nový Mac:** zo zálohy na Google odšifruj priečinok `FDC-podpis` do domovského priečinka, spusti `chmod 700 ~/FDC-podpis; chmod 600 ~/FDC-podpis/*.key`, nainštaluj `gh` a vyskúšaj `python3 mac/podpis.py --iba-over`.

**Stratený hlavný kľúč alebo heslo:** počítače fungujú ďalej, iba nedostanú novú verziu.
1. Zo zálohy vyber záložný kľúč.
2. Vytvor nový hlavný kľúč, jeho verejnú časť daj do `strazca/kluce` a do HelpDesku.
3. Zostav novú verziu a podpíš ju `python3 mac/podpis.py --zalozny --zrus-hlavny`. Počítače starý hlavný kľúč prestanú prijímať a od tejto verzie poznajú nový.

**Uniknutý hlavný kľúč:** hneď zastav rozosielanie v HelpDesku a urob to isté čo pri strate. Kto má iba kľúč bez prístupu k HelpDesku, na počítače ešte nič nedostane.

**Stratené oba kľúče:** nové verzie treba rozoslať inak, napríklad cez Ateru, spolu s novým strážcom.
