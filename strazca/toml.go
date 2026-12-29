package main

import (
	"regexp"
	"strings"
)

// Stačí čítať jednoduché riadky meno = hodnota, celý TOML netreba.
func hodnotaToml(t, meno string) string {
	r := regexp.MustCompile(`(?m)^\s*["']?` + regexp.QuoteMeta(meno) + `["']?\s*=\s*(.*?)\s*$`).FindStringSubmatch(t)
	if r == nil {
		return ""
	}
	return strings.ToLower(strings.Trim(r[1], `"'`))
}

var zastavenie = regexp.MustCompile(`(?m)^[ \t]*["']?stop-service["']?[ \t]*=.*(\n|$)`)

// bezZastavenia zruší voľbu „Zastaviť službu“ z okna programu. S ňou by služba bežala, ale na server sa neprihlásila.
func bezZastavenia(t string) string { return zastavenie.ReplaceAllString(t, "") }

var potvrdene = regexp.MustCompile(`(?m)^(\s*key_confirmed\s*=\s*)true`)

// bezPotvrdenia zruší potvrdenie od servera, celkové aj podľa jednotlivých serverov.
func bezPotvrdenia(t string) string {
	t = potvrdene.ReplaceAllString(t, "${1}false")
	i := strings.Index(t, "[keys_confirmed]")
	if i < 0 {
		return t
	}
	z := t[i+len("[keys_confirmed]"):]
	koniec := len(z)
	if j := strings.Index(z, "\n["); j >= 0 {
		koniec = j
	}
	return t[:i+len("[keys_confirmed]")] + regexp.MustCompile(`(?m)=\s*true`).ReplaceAllString(z[:koniec], "= false") + z[koniec:]
}
