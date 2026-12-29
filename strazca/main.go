// Strážca AjkaDesku: prejde z RustDesku na AjkaDesk, drží ho aktuálny a pri chybe vráti predošlý stav.
// Spúšťa ho naplánovaná úloha pod účtom SYSTEM. Prijme iba verziu podpísanú kľúčom FDC.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func rdText(s StavRustDesk) string { return [...]string{"ziadny", "nas", "cudzi", "vypnuty"}[s] }

func hlasenie(p Pocitac, st *Stav, vlastny string) Hlasenie {
	v, bezi := p.AjkaDesk()
	h := Hlasenie{Verzia: v, Vysledok: st.Vysledok, Text: skrat(st.Text, 300), RustDesk: rdText(p.RustDesk()), Strazca: vlastny, Predosla: st.Predosla, Windows: verziaWindows()}
	if v != "" && !bezi && st.Vysledok != "vypnuta" {
		h.Vysledok = "nebezi"
	}
	for z := range st.Pokusy {
		if h.Zla == "" || novsia(z, h.Zla) {
			h.Zla = z
		}
	}
	return h
}

func skrat(t string, n int) string {
	r := []rune(strings.ReplaceAll(t, "\n", " "))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func beh(dir string) error {
	odomkni, err := zamkni(cesta(dir, "zamok"))
	if err != nil {
		return nil // iný beh ešte pracuje
	}
	defer odomkni()
	var n Nastavenie
	if err := nacitajJSON(cesta(dir, "nastavenie.json"), &n); err != nil {
		return err
	}
	if err := n.over(); err != nil {
		return err
	}
	sluzbaPristupu := vratPristup // vydanie bez prístupu technikov zruší aj službu, ktorá by ostala zo skoršej skúšky
	if pristupTechnikov {
		sluzbaPristupu = zabezpecSluzbu
	}
	if err := sluzbaPristupu(dir); err != nil {
		zapis(dir, "služba prístupu: "+err.Error()) // aktualizácie na nej nestoja
	}
	st := &Stav{}
	if err := nacitajJSON(cesta(dir, "stav.json"), st); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stav.json: %w", err)
	}
	uloz := func() error { return ulozJSON(cesta(dir, "stav.json"), st) }
	p := novyPocitac(n, dir)
	s := &Strazca{p: p, dir: dir, stav: st, uloz: uloz, stiahni: func(m Manifest, f Subor, kam string) error { return stiahniSubor(n.HelpDesk, f, kam) }}
	ja := vlastnyOdtlacok()
	if err := s.Obnova(); err != nil {
		zapis(dir, "obnova: "+err.Error())
	}
	pl, err := spytajSa(n, hlasenie(p, st, ja))
	var ciel *Manifest
	if err == nil {
		ciel, err = pl.manifest(doverovane(), st.ZruseneKluce)
	}
	if err != nil {
		// Bez platného plánu sa nič nemení, iba sa stráži, či program beží.
		zapis(dir, "plán: "+err.Error())
		ciel, pl = nil, Plan{}
	}
	if ciel != nil {
		for _, k := range ciel.ZrusKluce {
			if sha256Tvar.MatchString(k) && k != ciel.PodpisalSo {
				if st.ZruseneKluce == nil {
					st.ZruseneKluce = map[string]bool{}
				}
				st.ZruseneKluce[k] = true
			}
		}
		if err := uloz(); err != nil {
			return err
		}
		if ja != "" && ja != ciel.Strazca.Sha256 && !novsia(st.Najvyssia, ciel.Verzia) {
			if err := s.vymenSeba(*ciel); err != nil {
				zapis(dir, "nový strážca: "+err.Error())
			} else {
				zapis(dir, "strážca vymenený, pokračuje nový")
				return nil
			}
		}
	}
	s.zapni = pl.Zapni
	pred := *st
	err = s.Cyklus(ciel, pl.NavratZ)
	if err != nil && !errors.Is(err, errNeskor) {
		zapis(dir, "beh: "+err.Error())
	}
	if e := uloz(); e != nil {
		return e
	}
	if st.Vysledok != pred.Vysledok || st.Verzia != pred.Verzia || st.Text != pred.Text {
		if _, e := spytajSa(n, hlasenie(p, st, ja)); e != nil {
			zapis(dir, "hlásenie: "+e.Error())
		}
	}
	if errors.Is(err, errNeskor) {
		return nil
	}
	return err
}

// vymenSeba: bežiaci súbor sa vo Windowse nedá prepísať, dá sa však premenovať.
func (s *Strazca) vymenSeba(m Manifest) error {
	ja, novy, stary := cesta(s.dir, m.Strazca.Meno), cesta(s.dir, "novy-strazca.exe"), cesta(s.dir, "stary-strazca.exe")
	if err := s.stiahni(m, m.Strazca, novy); err != nil {
		return err
	}
	if err := skusSpustit(novy); err != nil {
		os.Remove(novy)
		return err
	}
	os.Remove(stary)
	if err := os.Rename(ja, stary); err != nil {
		return err
	}
	if err := os.Rename(novy, ja); err != nil {
		os.Rename(stary, ja)
		return err
	}
	return nil
}

func zapis(dir, t string) {
	c := cesta(dir, "zaznam.txt")
	if i, err := os.Stat(c); err == nil && i.Size() > 500_000 {
		os.Remove(c + ".1")
		os.Rename(c, c+".1")
	}
	f, err := os.OpenFile(c, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  %s\r\n", time.Now().Format("2006-01-02 15:04:05"), t)
}

// errVrateny: na počítači človek ručne vrátil RustDesk, inštalácia ho nesmie prepísať. Zruší to --povol-znova.
var errVrateny = errors.New("na tomto počítači človek vrátil RustDesk")

func main() {
	if len(os.Args) < 2 {
		fmt.Println("AjkaDesk-strazca --instaluj nastavenie.json | --beh | --stav | --navrat-rustdesk | --povol-znova | --odinstaluj | --skuska")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "--skuska":
		if len(doverovane()) == 0 {
			err = errors.New("chýbajú podpisové kľúče")
		} else {
			fmt.Println("ok")
		}
	case "--beh":
		x, _ := os.Executable()
		err = beh(filepath.Dir(x))
	case "--sluzba":
		if !pristupTechnikov {
			err = errors.New("toto vydanie prístup technikov nemá")
			break
		}
		x, _ := os.Executable()
		err = sluzbaBeh(filepath.Dir(x))
	case "--stav-pristupu":
		fmt.Println(stavPristupu(priecinok()))
	case "--stav":
		var st Stav
		if err = nacitajJSON(cesta(priecinok(), "stav.json"), &st); err == nil {
			b, _ := json.Marshal(st)
			fmt.Println(string(b))
		}
	case "--instaluj":
		if len(os.Args) != 3 {
			err = errors.New("chýba súbor s nastavením")
		} else {
			err = instalujSeba(os.Args[2])
		}
	case "--navrat-rustdesk":
		err = navratNaRustDesk()
	case "--povol-znova":
		err = povolZnova(priecinok())
	case "--odinstaluj":
		if err = odinstalujSeba(); err == nil {
			fmt.Println("ok, AjkaDesk ostáva nainštalovaný, aktualizovať sa už nebude")
		}
	default:
		err = errors.New("neznámy príkaz")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "chyba:", err)
		if errors.Is(err, errVrateny) {
			os.Exit(3)
		}
		os.Exit(1)
	}
}

// povolZnova zruší ručný návrat: DesktopInfo smie strážcu znova nainštalovať a vrátená verzia sa smie skúsiť znova.
func povolZnova(d string) error {
	st := &Stav{}
	if err := nacitajJSON(cesta(d, "stav.json"), st); err == nil {
		st.Zakazane, st.Pokusy = nil, nil
		if err := ulozJSON(cesta(d, "stav.json"), st); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(cesta(d, "rucny-navrat")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
