package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Nastavenie zapíše DesktopInfo pri inštalácii. Kluc = HMAC-SHA256(kľúč počítača z HelpDesku, "ajkadesk") hex,
// takže HelpDesk si ho vie odvodiť sám a strážca nepozná kľúč, ktorým DesktopInfo šifruje svoje správy.
type Nastavenie struct {
	HelpDesk string `json:"helpdesk"` // http://fdcs2.ddns.net:17462
	ID       string `json:"id"`
	Kluc     string `json:"kluc"`
	Server   string `json:"server"` // RustDesk server, fdcs2.ddns.net
}

func (n Nastavenie) over() error {
	u, err := url.Parse(n.HelpDesk)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.Trim(u.Path, "/") != "" {
		return errors.New("zlá adresa HelpDesku")
	}
	if k, err := hex.DecodeString(n.Kluc); err != nil || len(k) != 32 {
		return errors.New("zlý kľúč")
	}
	if b, err := hex.DecodeString(n.ID); err != nil || len(b) != 16 {
		return errors.New("zlé ID")
	}
	if n.Server == "" || strings.ContainsAny(n.Server, "/: \r\n") {
		return errors.New("zlý server")
	}
	return nil
}

type Hlasenie struct {
	Verzia   string `json:"verzia"`
	Vysledok string `json:"vysledok"`
	Text     string `json:"text"`
	RustDesk string `json:"rustdesk"` // ziadny, nas, cudzi, vypnuty
	Strazca  string `json:"strazca"`  // sha256 bežiaceho strážcu
	Zla      string `json:"zla"`      // verzia, ktorá tu neprešla
	Predosla string `json:"predosla"`
	Windows  string `json:"windows"`
}

type Plan struct {
	Manifest string `json:"manifest"` // base64, prázdne = nič nové
	Podpis   string `json:"podpis"`
	NavratZ  string `json:"navrat_z"`
}

func mac(k []byte, t string) string {
	h := hmac.New(sha256.New, k)
	h.Write([]byte(t))
	return hex.EncodeToString(h.Sum(nil))
}

func sucet(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

var klient = &http.Client{Timeout: 30 * time.Second}

// spytajSa pošle stav a dostane plán. Odpoveď je podpísaná tým istým kľúčom a viazaná na túto otázku.
func spytajSa(n Nastavenie, h Hlasenie) (Plan, error) {
	var p Plan
	k, _ := hex.DecodeString(n.Kluc)
	telo, _ := json.Marshal(h)
	cas := strconv.FormatInt(time.Now().Unix(), 10)
	pod := mac(k, "plan|"+n.ID+"|"+cas+"|"+sucet(telo))
	r, err := http.NewRequest("POST", strings.TrimRight(n.HelpDesk, "/")+"/ad?op=plan", bytes.NewReader(telo))
	if err != nil {
		return p, err
	}
	r.Header.Set("X-Fdc-Kto", n.ID)
	r.Header.Set("X-Fdc-Cas", cas)
	r.Header.Set("X-Fdc-Podpis", pod)
	o, err := klient.Do(r)
	if err != nil {
		return p, err
	}
	defer o.Body.Close()
	b, err := io.ReadAll(io.LimitReader(o.Body, 100_001))
	if err != nil {
		return p, err
	}
	if o.StatusCode != 200 || len(b) > 100_000 {
		return p, fmt.Errorf("HelpDesk odpovedal %d", o.StatusCode)
	}
	if subtle.ConstantTimeCompare([]byte(o.Header.Get("X-Fdc-Podpis")), []byte(mac(k, "odpoved|"+pod+"|"+sucet(b)))) != 1 {
		return p, errors.New("odpoveď HelpDesku nemá platný podpis")
	}
	return p, json.Unmarshal(b, &p)
}

func (p Plan) manifest(kluce []Kluc, zrusene map[string]bool) (*Manifest, error) {
	if p.Manifest == "" {
		return nil, nil
	}
	m, err := base64.StdEncoding.DecodeString(p.Manifest)
	if err != nil {
		return nil, err
	}
	s, err := base64.StdEncoding.DecodeString(p.Podpis)
	if err != nil {
		return nil, err
	}
	v, err := over(m, s, kluce, zrusene)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func overSubor(cesta, sha string, velkost int64) error {
	f, err := os.Open(cesta)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if sha == "" || hex.EncodeToString(h.Sum(nil)) != sha || (velkost >= 0 && n != velkost) {
		return errors.New("odtlačok nesedí")
	}
	return nil
}

// stiahniSubor skúsi HelpDesk, potom GitHub. Rozhoduje iba odtlačok z podpísaného manifestu.
func stiahniSubor(helpdesk string, m Manifest, s Subor, kam string) error {
	if overSubor(kam, s.Sha256, s.Velkost) == nil {
		return nil
	}
	c := &http.Client{Timeout: 30 * time.Minute}
	var chyby []error
	for _, u := range []string{strings.TrimRight(helpdesk, "/") + "/ad/" + s.Sha256, m.Povod + s.Meno} {
		if err := stiahniZ(c, u, s, kam); err != nil {
			chyby = append(chyby, err)
			continue
		}
		return nil
	}
	return errors.Join(chyby...)
}

func stiahniZ(c *http.Client, u string, s Subor, kam string) error {
	o, err := c.Get(u)
	if err != nil {
		return err
	}
	defer o.Body.Close()
	if o.StatusCode != 200 {
		return fmt.Errorf("%s: %d", o.Request.URL.Host, o.StatusCode)
	}
	t := kam + ".cast"
	defer os.Remove(t)
	f, err := os.OpenFile(t, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(o.Body, s.Velkost+1))
	if e := f.Sync(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err := overSubor(t, s.Sha256, s.Velkost); err != nil {
		return err
	}
	if err := os.Rename(t, kam); err != nil {
		return err
	}
	// Antivírus môže súbor zmazať až po dopísaní.
	return overSubor(kam, s.Sha256, s.Velkost)
}

func ulozJSON(cesta string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	t := cesta + ".nove"
	f, err := os.OpenFile(t, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if e := f.Sync(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(t, cesta)
}

func nacitajJSON(cesta string, v any) error {
	b, err := os.ReadFile(cesta)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func cesta(dir, meno string) string { return filepath.Join(dir, meno) }
