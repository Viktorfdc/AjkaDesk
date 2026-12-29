package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"ajkadesk/strazca/obalka"
)

// Povolenie prístupu podpisuje človek na Macu rovnakým kľúčom ako verzie, zoznamom konkrétnych počítačov.
// Bez neho strážca prístup nezapne a heslo nenastaví, nech HelpDesk pošle čokoľvek. Kto ovládne HelpDesk,
// sa teda nedostane na počítač, ktorý povolený nebol, a otázku na obrazovke nevynechá.
const kontextPristup = "AjkaDesk pristup v1\n"

const (
	rezimBezOtazky = 0
	rezimSOtazkou  = 1
	rezimZakaz     = 2
	povolenieMax   = 400 * 24 * time.Hour
)

type Povolenie struct {
	Cislo int64 `json:"cislo"` // čas podpisu, staršie povolenie už nikdy neprejde
	Do    int64 `json:"do"`
	Rezim int   `json:"rezim"`
}

func (v *Povolenie) plati(t time.Time) bool {
	return v != nil && t.Unix() < v.Do && (v.Rezim == rezimBezOtazky || v.Rezim == rezimSOtazkou)
}

// overPovolenie vráti povolenie pre počítač id zo zoznamu podpísaného na Macu.
func overPovolenie(m64, p64, id string, kluce []Kluc, zrusene map[string]bool) (*Povolenie, error) {
	m, err := base64.StdEncoding.DecodeString(m64)
	if err != nil {
		return nil, err
	}
	p, err := base64.StdEncoding.DecodeString(p64)
	if err != nil {
		return nil, err
	}
	if podpisal(kontextPristup, m, p, kluce, zrusene) == "" {
		return nil, errors.New("podpis povolenia nie je platný")
	}
	var z struct {
		Schema   int            `json:"schema"`
		Cislo    int64          `json:"cislo"`
		Do       int64          `json:"do"`
		Pocitace map[string]int `json:"pocitace"`
	}
	if err := json.Unmarshal(m, &z); err != nil {
		return nil, err
	}
	r, je := z.Pocitace[obalka.Sucet([]byte("pristup|" + id))[:32]] // v zozname sú iba odtlačky, počítač sa z neho o iných nič nedozvie
	switch {
	case z.Schema != 1 || z.Cislo <= 0 || z.Do <= z.Cislo || z.Do-z.Cislo > int64(povolenieMax/time.Second):
		return nil, errors.New("zlé povolenie")
	case !je:
		return nil, errors.New("povolenie nie je pre tento počítač")
	case r < rezimBezOtazky || r > rezimZakaz:
		return nil, errors.New("neznámy režim povolenia")
	}
	return &Povolenie{z.Cislo, z.Do, r}, nil
}
