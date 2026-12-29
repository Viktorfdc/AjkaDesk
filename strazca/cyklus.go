package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Pocitac je všetko, čo strážca na počítači robí. Skúšky ho nahrádzajú vymysleným.
type Pocitac interface {
	AjkaDesk() (verzia string, bezi bool) // prázdna verzia = nie je nainštalovaný
	RustDesk() StavRustDesk
	VypnutaClovekom(program string) bool // službu niekto zámerne vypol, nie je to pád
	PrebiehaSpojenie() bool
	ServerDostupny() bool
	ID(program string) string
	Zastav(program string) error
	Spusti(program string) error
	VypniRustDesk() error // služba zastavená a vypnutá, inštalácia ostáva
	ZapniRustDesk() error
	Zalohuj(program, kam string) error
	Obnov(program, odkial string) error
	PrenesNastavenia() error // z RustDesku do AjkaDesku
	PripravOverenie() error  // vymaže potvrdenie servera, aby ho nová verzia musela získať nanovo
	ServerPotvrdil() bool    // server AjkaDesk po štarte znova prijal
	Instaluj(msi string) error
	Odinstaluj(msi string) error
	OdstranRustDesk() error
	Teraz() time.Time
	Cakaj(time.Duration)
}

type StavRustDesk int

const (
	ZiadnyRustDesk  StavRustDesk = iota
	NasRustDesk                  // používa náš server
	CudziRustDesk                // iný server, nesiahame naň
	VypnutyRustDesk              // vypli sme ho pri prechode
)

// Stav prežije reštart. Prebieha sa zapíše pred zásahom, takže po výpadku prúdu sa ďalší beh vie vrátiť.
type Stav struct {
	Verzia        string            `json:"verzia"`
	Predosla      string            `json:"predosla,omitempty"`
	Odtlacky      map[string]string `json:"odtlacky,omitempty"` // verzia -> sha256 uloženej inštalačky
	Najvyssia     string            `json:"najvyssia,omitempty"`
	Prebieha      string            `json:"prebieha,omitempty"`
	PrebiehaZ     string            `json:"prebieha_z,omitempty"`
	IDPred        string            `json:"id_pred,omitempty"`
	Pokusy        map[string]int    `json:"pokusy,omitempty"`
	Zakazane      map[string]bool   `json:"zakazane,omitempty"`
	RustDeskVypol int64             `json:"rustdesk_vypol,omitempty"`
	OdlozeneOd    int64             `json:"odlozene_od,omitempty"`
	NejdeSpustit  int               `json:"nejde_spustit,omitempty"` // koľkokrát za sebou AjkaDesk nešiel spustiť
	ZruseneKluce  map[string]bool   `json:"zrusene_kluce,omitempty"`
	Vysledok      string            `json:"vysledok"`
	Text          string            `json:"text,omitempty"`
}

const (
	zRustDesku      = "rustdesk"
	zNicoho         = "nic"
	pokusovMax      = 2
	rustDeskOdstran = 14 * 24 * time.Hour
	overenieDo      = 4 * time.Minute
	stabilneAspon   = 20 * time.Second
	odkladMax       = 3 * 24 * time.Hour
)

var errNeskor = errors.New("neskôr")

type Strazca struct {
	p       Pocitac
	dir     string
	zapni   bool // človek v HelpDesku pri tomto počítači povolil zapnúť vypnutú službu
	stav    *Stav
	uloz    func() error
	stiahni func(m Manifest, s Subor, kam string) error
}

func (s *Strazca) zaloha() string { return filepath.Join(s.dir, "zaloha") }
func (s *Strazca) msi(verzia string) string {
	return filepath.Join(s.dir, "AjkaDesk-"+verzia+"-x86_64.msi")
}
func (s *Strazca) hlas(v, t string) { s.stav.Vysledok, s.stav.Text = v, t }

// Obnova dokončí alebo vráti prácu prerušenú vypnutím počítača.
func (s *Strazca) Obnova() error {
	if s.stav.Prebieha == "" {
		return nil
	}
	if err := s.overBeh(s.stav.Prebieha, s.stav.IDPred); err == nil {
		return s.uspech(s.stav.Prebieha)
	}
	return s.navrat(errors.New("práca bola prerušená vypnutím počítača"))
}

// Cyklus urobí najviac jednu zmenu. ciel je už overený manifest alebo nil.
// navratZ je verzia, ktorú HelpDesk stiahol. Vráti sa iba počítač, ktorý ju práve má, aby sa pokyn nevykonal dvakrát.
func (s *Strazca) Cyklus(ciel *Manifest, navratZ string) error {
	if err := s.Obnova(); err != nil {
		return err
	}
	if navratZ != "" && navratZ == s.stav.Verzia {
		return s.naPredoslu(errors.New("návrat na pokyn z HelpDesku"))
	}
	if err := s.uprac(); err != nil {
		return err
	}
	mam, bezi := s.p.AjkaDesk()
	inst := mam != ""
	program := "AjkaDesk"
	if !inst && s.p.RustDesk() == NasRustDesk {
		program = "RustDesk"
	}
	// Vypnutú službu mohol niekto chcieť vypnúť, vzdialený prístup sa preto potichu nezapína.
	if !s.zapni && (inst || program == "RustDesk") && s.p.VypnutaClovekom(program) {
		s.hlas("vypnuta", "Službu "+program+" vypol používateľ. Zapnem ju, až keď to v HelpDesku povolíš.")
		return nil
	}
	if ciel == nil || (inst && !novsia(ciel.Verzia, mam)) {
		if inst && !bezi {
			// Oprava: služba spadla alebo ju niekto zastavil.
			if err := s.p.Spusti("AjkaDesk"); err != nil {
				s.hlas("nebezi", "AjkaDesk nebeží a nejde spustiť: "+err.Error())
				s.stav.NejdeSpustit++
				// Napríklad ho zmazal antivírus. Kým je RustDesk iba odložený, počítač bez prístupu neostane.
				if s.stav.NejdeSpustit >= pokusovMax && s.stav.Verzia != "" && s.p.RustDesk() == VypnutyRustDesk {
					s.stav.NejdeSpustit, s.stav.Predosla = 0, ""
					return s.naPredoslu(fmt.Errorf("AjkaDesk nejde spustiť, možno ho odstránil antivírus: %w", err))
				}
				return err
			}
			s.stav.NejdeSpustit = 0
			s.hlas("opravene", "AjkaDesk nebežal, znova som ho spustil.")
			return nil
		}
		if inst {
			s.stav.NejdeSpustit = 0
			s.hlas("ok", "")
		} else {
			s.hlas("caka", "")
		}
		return nil
	}
	v := ciel.Verzia
	if s.stav.Zakazane[v] {
		s.hlas("zlyhala", s.stav.Text)
		return nil
	}
	if novsia(s.stav.Najvyssia, v) {
		return fmt.Errorf("verzia %s je staršia ako %s, odmietam", v, s.stav.Najvyssia)
	}
	return s.nasad(*ciel, mam)
}

func (s *Strazca) nasad(m Manifest, mam string) error {
	z := zNicoho
	rd := s.p.RustDesk()
	if mam != "" {
		z = mam
	} else if rd == CudziRustDesk {
		s.hlas("cudzi", "Na počítači je RustDesk s iným serverom, nemením ho.")
		return nil
	} else if rd == NasRustDesk {
		z = zRustDesku
	}
	if !s.p.ServerDostupny() {
		s.hlas("odlozene", "Server AjkaDesku nie je dostupný, bez neho by sa výsledok nedal overiť.")
		return errNeskor
	}
	if s.p.PrebiehaSpojenie() {
		t := s.p.Teraz()
		if s.stav.OdlozeneOd == 0 {
			s.stav.OdlozeneOd = t.Unix()
		}
		noc := t.Hour() >= 1 && t.Hour() < 5
		if !noc || t.Sub(time.Unix(s.stav.OdlozeneOd, 0)) < odkladMax {
			s.hlas("odlozene", "Niekto je práve pripojený.")
			return errNeskor
		}
	}
	msi := s.msi(m.Verzia)
	if err := s.stiahni(m, m.Msi, msi); err != nil {
		s.hlas("stiahnutie", "Inštalačka sa nedá stiahnuť alebo ju odstránil antivírus: "+err.Error())
		return err
	}
	st := s.stav
	st.OdlozeneOd = 0
	st.IDPred = ""
	program := "AjkaDesk"
	if z == zRustDesku {
		program = "RustDesk"
	}
	if z != zNicoho {
		if st.IDPred = s.p.ID(program); st.IDPred == "" {
			s.hlas("odlozene", program+" nevrátil svoje ID, nič nemením.")
			return errNeskor
		}
	}
	if st.Odtlacky == nil {
		st.Odtlacky = map[string]string{}
	}
	st.Odtlacky[m.Verzia] = m.Msi.Sha256
	// Stará záloha by pri návrate vrátila staré heslo. Ak sa nová nestihne urobiť, nastavenia ostali nezmenené.
	if err := os.RemoveAll(s.zaloha()); err != nil {
		return err
	}
	st.Prebieha, st.PrebiehaZ = m.Verzia, z
	if err := s.uloz(); err != nil {
		return err
	}
	if err := s.vymen(program, z, msi); err != nil {
		return s.navrat(err)
	}
	return s.uspech(m.Verzia)
}

func (s *Strazca) vymen(program, z, msi string) error {
	if z == zRustDesku {
		if err := s.p.VypniRustDesk(); err != nil {
			return err
		}
	} else if z != zNicoho {
		if err := s.p.Zastav(program); err != nil {
			return err
		}
	}
	if z != zNicoho {
		if err := s.p.Zalohuj(program, s.zaloha()); err != nil {
			return err
		}
	}
	if z == zRustDesku {
		if err := s.p.PrenesNastavenia(); err != nil {
			return err
		}
	}
	if z != zNicoho {
		if err := s.p.PripravOverenie(); err != nil {
			return err
		}
	}
	if err := s.p.Instaluj(msi); err != nil {
		return err
	}
	return s.overBeh(s.stav.Prebieha, s.stav.IDPred)
}

// overBeh: služba beží, server počítač znova prijal, ID sa nezmenilo a chvíľu to tak aj ostane.
func (s *Strazca) overBeh(verzia, id string) error {
	if v, _ := s.p.AjkaDesk(); v != verzia {
		return fmt.Errorf("nainštalovaná je verzia „%s“, čakám %s", v, verzia)
	}
	dobre := func() (bool, string) {
		if _, bezi := s.p.AjkaDesk(); !bezi {
			return false, "služba AjkaDesk nebeží"
		}
		if !s.p.ServerPotvrdil() {
			return false, "server AjkaDesk neprijal"
		}
		return true, ""
	}
	konec := s.p.Teraz().Add(overenieDo)
	var od time.Time
	preco := ""
	for {
		ok, co := dobre()
		if ok {
			nove := s.p.ID("AjkaDesk")
			if nove == "" {
				ok, co = false, "program nevrátil ID"
			} else if id != "" && nove != id {
				return fmt.Errorf("zmenilo sa ID z %s na %s", id, nove)
			}
		}
		t := s.p.Teraz()
		if !ok {
			od, preco = time.Time{}, co
		} else if od.IsZero() {
			od = t
		} else if t.Sub(od) >= stabilneAspon {
			return nil
		}
		if t.After(konec) {
			if preco == "" {
				preco = "program sa neustálil"
			}
			return errors.New(preco)
		}
		s.p.Cakaj(5 * time.Second)
	}
}

func (s *Strazca) uspech(v string) error {
	st := s.stav
	if st.PrebiehaZ == zRustDesku {
		st.RustDeskVypol = s.p.Teraz().Unix()
	}
	if _, ok := casti(st.PrebiehaZ); ok && st.PrebiehaZ != v {
		st.Predosla = st.PrebiehaZ
	}
	if novsia(v, st.Najvyssia) {
		st.Najvyssia = v
	}
	st.Verzia, st.Prebieha, st.PrebiehaZ, st.IDPred = v, "", "", ""
	s.hlas("aktualizovane", "")
	for w := range st.Odtlacky {
		if w != v && w != st.Predosla {
			os.Remove(s.msi(w))
			delete(st.Odtlacky, w)
		}
	}
	return s.uloz()
}

// navrat dá počítač do stavu pred zmenou. Vracia pôvodnú chybu, prípadne aj chybu návratu.
func (s *Strazca) navrat(preco error) error {
	st := s.stav
	v, z := st.Prebieha, st.PrebiehaZ
	var err error
	switch z {
	case zRustDesku:
		if mam, _ := s.p.AjkaDesk(); mam != "" {
			err = s.p.Odinstaluj(s.msi(v))
		}
		// RustDesk zapnúť vždy, aj keď sa AjkaDesk nepodarilo odstrániť.
		if e := s.p.Zastav("AjkaDesk"); e != nil && err == nil {
			err = e
		}
		if _, e := os.Stat(s.zaloha()); e == nil {
			if e := s.p.Obnov("RustDesk", s.zaloha()); e != nil {
				err = e
			}
		}
		if e := s.p.ZapniRustDesk(); e != nil {
			err = e
		}
	case zNicoho:
		if mam, _ := s.p.AjkaDesk(); mam != "" {
			err = s.p.Odinstaluj(s.msi(v))
		}
	default:
		err = s.vratVerziu(v, z)
	}
	if st.Pokusy == nil {
		st.Pokusy = map[string]int{}
	}
	if st.Pokusy[v]++; st.Pokusy[v] >= pokusovMax {
		if st.Zakazane == nil {
			st.Zakazane = map[string]bool{}
		}
		st.Zakazane[v] = true
	}
	if err != nil {
		// Prebieha ostáva zapísané, ďalší beh to skúsi znova.
		s.hlas("navrat_zlyhal", fmt.Sprintf("Verzia %s neprešla (%v) a návrat sa nepodaril: %v", v, preco, err))
		s.uloz()
		return errors.Join(preco, err)
	}
	st.Prebieha, st.PrebiehaZ, st.IDPred = "", "", ""
	s.hlas("vratene", fmt.Sprintf("Verzia %s neprešla (%v), vrátil som predošlý stav.", v, preco))
	if e := s.uloz(); e != nil {
		return e
	}
	return preco
}

func (s *Strazca) vratVerziu(zla, dobra string) error {
	msi := s.msi(dobra)
	if err := overSubor(msi, s.stav.Odtlacky[dobra], -1); err != nil {
		return fmt.Errorf("uložená verzia %s: %w", dobra, err)
	}
	if err := s.p.Zastav("AjkaDesk"); err != nil {
		return err
	}
	// Windows Installer staršiu verziu cez novšiu nenainštaluje, preto najprv odinštalovať.
	if mam, _ := s.p.AjkaDesk(); mam != "" {
		if err := s.p.Odinstaluj(s.msi(zla)); err != nil {
			return err
		}
	}
	if _, e := os.Stat(s.zaloha()); e == nil {
		if err := s.p.Obnov("AjkaDesk", s.zaloha()); err != nil {
			return err
		}
	}
	if err := s.p.PripravOverenie(); err != nil {
		return err
	}
	if err := s.p.Instaluj(msi); err != nil {
		return err
	}
	return s.overBeh(dobra, s.stav.IDPred)
}

// naPredoslu: návrat na pokyn z HelpDesku alebo človeka, iba na to, čo na tomto počítači už bežalo.
func (s *Strazca) naPredoslu(pokyn error) error {
	st := s.stav
	z, na := st.Verzia, st.Predosla
	if na == "" {
		if s.p.RustDesk() != VypnutyRustDesk || z == "" {
			s.hlas("ok", "Nie je sa kam vrátiť.")
			return nil
		}
		st.Prebieha, st.PrebiehaZ = z, zRustDesku
	} else {
		if err := overSubor(s.msi(na), st.Odtlacky[na], -1); err != nil {
			s.hlas("ok", "Predošlá verzia už nie je uložená: "+err.Error())
			return nil
		}
		st.Prebieha, st.PrebiehaZ = z, na
	}
	if s.p.PrebiehaSpojenie() {
		st.Prebieha, st.PrebiehaZ = "", ""
		s.hlas("odlozene", "Niekto je práve pripojený.")
		return errNeskor
	}
	st.IDPred = s.p.ID("AjkaDesk")
	if err := s.p.Zastav("AjkaDesk"); err != nil {
		return err
	}
	// Vrátiť treba dnešné nastavenia (napr. nové heslo), nie tie spred aktualizácie.
	if na != "" {
		if err := s.p.Zalohuj("AjkaDesk", s.zaloha()); err != nil {
			s.p.Spusti("AjkaDesk")
			st.Prebieha, st.PrebiehaZ = "", ""
			return err
		}
	} else if err := os.RemoveAll(s.zaloha()); err != nil {
		return err
	}
	if err := s.uloz(); err != nil {
		return err
	}
	if err := s.navrat(pokyn); !errors.Is(err, pokyn) || st.Prebieha != "" {
		return err
	}
	if st.Zakazane == nil {
		st.Zakazane = map[string]bool{}
	}
	st.Zakazane[z] = true
	st.Verzia, st.Predosla = na, ""
	if na == "" {
		st.RustDeskVypol = 0
	}
	return s.uloz()
}

// uprac po dvoch týždňoch bez problémov odinštaluje starý RustDesk.
func (s *Strazca) uprac() error {
	st := s.stav
	if st.RustDeskVypol == 0 || s.p.Teraz().Sub(time.Unix(st.RustDeskVypol, 0)) < rustDeskOdstran {
		return nil
	}
	mam, bezi := s.p.AjkaDesk()
	if mam == "" || !bezi || !s.p.ServerPotvrdil() || s.p.PrebiehaSpojenie() {
		return nil
	}
	if s.p.RustDesk() == VypnutyRustDesk {
		if err := s.p.OdstranRustDesk(); err != nil {
			s.hlas("ok", "Starý RustDesk sa nepodarilo odinštalovať: "+err.Error())
			st.RustDeskVypol = s.p.Teraz().Unix() // skúsiť o ďalšie dva týždne
			return s.uloz()
		}
	}
	st.RustDeskVypol = 0
	return s.uloz()
}
