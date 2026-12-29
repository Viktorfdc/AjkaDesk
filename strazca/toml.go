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

// surovy vráti zápis hodnoty presne tak, ako je v súbore, aby sa dal neskôr vrátiť. Bez sekcie hľadá pred prvou z nich.
func surovy(t, sekcia, meno string) string {
	v, _ := riadokToml(t, sekcia, meno, nil)
	return v
}

// zmenRiadok nastaví alebo pri prázdnej hodnote zruší jeden riadok. Ostatný obsah nemení.
func zmenRiadok(t, sekcia, meno, surova string) string {
	_, n := riadokToml(t, sekcia, meno, &surova)
	return n
}

func riadokToml(t, sekcia, meno string, nova *string) (stara, vysledok string) {
	var von []string
	teraz, vlozene := "", false
	vloz := func() {
		if nova != nil && !vlozene && teraz == sekcia && *nova != "" {
			k := len(von)
			for k > 0 && strings.TrimSpace(von[k-1]) == "" {
				k--
			}
			von = append(von[:k], append([]string{meno + " = " + *nova}, von[k:]...)...)
		}
		vlozene = vlozene || teraz == sekcia
	}
	for _, r := range strings.Split(t, "\n") {
		x := strings.TrimSpace(r)
		if strings.HasPrefix(x, "[") && strings.HasSuffix(x, "]") {
			vloz()
			teraz = strings.Trim(x, "[] ")
		} else if i := strings.Index(x, "="); i > 0 && teraz == sekcia && strings.Trim(strings.TrimSpace(x[:i]), `"'`) == meno {
			stara = strings.TrimSpace(x[i+1:])
			continue
		}
		von = append(von, r)
	}
	vloz()
	if nova != nil && !vlozene && *nova != "" {
		von = append(von, "["+sekcia+"]", meno+" = "+*nova, "")
	}
	return stara, strings.Join(von, "\n")
}
