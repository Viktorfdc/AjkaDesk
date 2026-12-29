//go:build !skuska

package main

import "embed"

const zdrojVydani = "https://github.com/Viktorfdc/AjkaDesk/releases/download/"

//go:embed kluce
var klucSubory embed.FS

// Hlavným sa podpisuje bežne. Záložný leží iba v zašifrovanej zálohe a slúži na výmenu hlavného, keď sa stratí alebo unikne.
func doverovane() []Kluc {
	var r []Kluc
	for _, n := range []string{"kluce/hlavny.pem", "kluce/zalozny.pem"} {
		if b, err := klucSubory.ReadFile(n); err == nil {
			if k, err := nacitajKluc(b); err == nil {
				r = append(r, k)
			}
		}
	}
	return r
}
