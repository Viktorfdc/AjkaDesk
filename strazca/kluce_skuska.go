//go:build skuska

package main

import "os"

// Iba pre skúšku na dočasnom počítači pri zostavovaní, do vydania sa tento súbor neprekladá.
const zdrojVydani = "https://github.com/Viktorfdc/AjkaDesk/releases/download/"

func doverovane() []Kluc {
	b, err := os.ReadFile(os.Getenv("AJKADESK_SKUSKA_KLUC"))
	if err != nil {
		return nil
	}
	k, err := nacitajKluc(b)
	if err != nil {
		return nil
	}
	return []Kluc{k}
}
