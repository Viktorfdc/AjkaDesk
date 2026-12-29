package main

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Podpisuje sa táto hlavička a presné bajty manifestu, aby podpis z iného programu nešiel použiť tu.
const kontext = "AjkaDesk manifest v1\n"

type Subor struct {
	Meno    string `json:"meno"`
	Velkost int64  `json:"velkost"`
	Sha256  string `json:"sha256"`
}

type Manifest struct {
	Schema     int      `json:"schema"`
	Verzia     string   `json:"verzia"`
	Commit     string   `json:"commit"`
	Msi        Subor    `json:"msi"`
	Strazca    Subor    `json:"strazca"`
	ZrusKluce  []string `json:"zrus_kluce,omitempty"`
	Povod      string   `json:"povod"`
	PodpisalSo string   `json:"-"`
}

type Kluc struct {
	Odtlacok string
	Verejny  *rsa.PublicKey
}

var verziaTvar = regexp.MustCompile(`^(\d{1,4})\.(\d{1,4})\.(\d{1,4})-(\d{1,4})$`)
var sha256Tvar = regexp.MustCompile(`^[0-9a-f]{64}$`)

func nacitajKluc(p []byte) (Kluc, error) {
	b, _ := pem.Decode(p)
	if b == nil {
		return Kluc{}, errors.New("kľúč nie je PEM")
	}
	v, err := x509.ParsePKIXPublicKey(b.Bytes)
	if err != nil {
		return Kluc{}, err
	}
	r, ok := v.(*rsa.PublicKey)
	if !ok || r.N.BitLen() < 3072 {
		return Kluc{}, errors.New("kľúč musí byť RSA aspoň 3072")
	}
	o := sha256.Sum256(b.Bytes)
	return Kluc{hex.EncodeToString(o[:]), r}, nil
}

func casti(v string) ([4]int, bool) {
	var c [4]int
	m := verziaTvar.FindStringSubmatch(v)
	if m == nil {
		return c, false
	}
	for i := range c {
		c[i], _ = strconv.Atoi(m[i+1])
	}
	return c, true
}

// novsia povie, či je a novšia ako b. Neznáma verzia je staršia ako každá platná.
func novsia(a, b string) bool {
	x, ok := casti(a)
	y, ok2 := casti(b)
	if !ok || !ok2 {
		return ok
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// podpisal vráti odtlačok kľúča, ktorým je text podpísaný, alebo prázdny reťazec.
func podpisal(hlavicka string, text, podpis []byte, kluce []Kluc, zrusene map[string]bool) (o string) {
	h := sha256.Sum256(append([]byte(hlavicka), text...))
	for _, k := range kluce {
		if !zrusene[k.Odtlacok] && rsa.VerifyPKCS1v15(k.Verejny, crypto.SHA256, h[:], podpis) == nil {
			o = k.Odtlacok
		}
	}
	return o
}

func over(manifest, podpis []byte, kluce []Kluc, zrusene map[string]bool) (Manifest, error) {
	m := Manifest{PodpisalSo: podpisal(kontext, manifest, podpis, kluce, zrusene)}
	if m.PodpisalSo == "" {
		return Manifest{}, errors.New("podpis verzie nie je platný")
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		return Manifest{}, err
	}
	if m.Schema != 1 {
		return Manifest{}, fmt.Errorf("neznáma schéma %d", m.Schema)
	}
	if _, ok := casti(m.Verzia); !ok {
		return Manifest{}, errors.New("zlá verzia v manifeste")
	}
	if m.Msi.Meno != "AjkaDesk-"+m.Verzia+"-x86_64.msi" || m.Strazca.Meno != "AjkaDesk-strazca.exe" {
		return Manifest{}, errors.New("zlý názov súboru v manifeste")
	}
	for _, s := range []Subor{m.Msi, m.Strazca} {
		if !sha256Tvar.MatchString(s.Sha256) || s.Velkost <= 0 || s.Velkost > 300<<20 {
			return Manifest{}, errors.New("zlý odtlačok alebo veľkosť v manifeste")
		}
	}
	if !strings.HasPrefix(m.Povod, zdrojVydani) || !strings.HasSuffix(m.Povod, "/v"+m.Verzia+"/") {
		return Manifest{}, errors.New("zlá adresa vydania v manifeste")
	}
	return m, nil
}
