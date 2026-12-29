package main

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"ajkadesk/strazca/obalka"
)

const heslo = "Abcdefghijklmnopqrstuvwx"

// falosny je malý HelpDesk podľa ROZHRANIA.
type falosny struct {
	t      *testing.T
	kluce  map[string][]byte
	fronta []map[string]any
	prisli []map[string]any
	hotovo int
}

func (f *falosny) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	id, op := r.Header.Get("X-Fdc-Kto"), r.URL.Query().Get("op")
	k := f.kluce[id]
	if k == nil || r.Header.Get("X-Fdc-Podpis") != obalka.Podpis(obalka.Odvod(k, "web"), op+"|"+id+"|"+r.Header.Get("X-Fdc-Cas")+"|"+obalka.Sucet(b)) {
		w.WriteHeader(404)
		return
	}
	switch op {
	case "vloz":
		js, _, err := obalka.Rozbal(k, obalka.Hore, id, b)
		if err != nil {
			f.t.Error(err)
		}
		var m map[string]any
		json.Unmarshal(js, &m)
		f.prisli = append(f.prisli, m)
		if m["typ"] == "registracia" {
			nk, _ := hex.DecodeString(m["kluc"].(string))
			f.kluce[m["id"].(string)] = nk
		}
	case "zober":
		var s []map[string]any
		for i, m := range f.fronta {
			js, _ := json.Marshal(m)
			s = append(s, map[string]any{"id": i, "data": base64.StdEncoding.EncodeToString(obalka.Zabal(k, obalka.Dole, id, js, nil))})
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": 1, "spravy": s})
		return
	case "hotovo":
		f.fronta = nil
		f.hotovo++
	}
	w.Write([]byte(`{"ok":1}`))
}

func (f *falosny) posledna() map[string]any { return f.prisli[len(f.prisli)-1] }

func pripravene(t *testing.T) (*technik, *falosny, *[]string) {
	kod := "ABCDEABCDEABCDEABCDE"
	f := &falosny{t: t, kluce: map[string][]byte{obalka.Sucet([]byte("FDC-HD-ID|" + kod))[:32]: nil}}
	k, _ := hex.DecodeString(obalka.Sucet([]byte("FDC-HD-KEY|" + kod)))
	f.kluce[obalka.Sucet([]byte("FDC-HD-ID|" + kod))[:32]] = k
	h := httptest.NewServer(f)
	t.Cleanup(h.Close)
	x := novyTechnik(filepath.Join(t.TempDir(), "s.json"))
	var ul []byte
	spojenia := &[]string{}
	x.uloz = func(b []byte) error { ul = b; return nil }
	x.nacit = func() ([]byte, error) { return ul, nil }
	x.zmaz = func() { ul = nil }
	x.pripoj = func(id, h string) error { *spojenia = append(*spojenia, id+" "+h); return nil }
	if err := x.sparuj(h.URL, "abcde-abcde-abcde-abcde"); err != nil {
		t.Fatal(err)
	}
	f.fronta = []map[string]any{{"typ": "registrovany", "meno": "Skusobny"}}
	x.krok()
	if x.pohlad().Meno != "Skusobny" || f.posledna()["typ"] != "ahoj" {
		t.Fatal(x.pohlad(), f.prisli)
	}
	return x, f, spojenia
}

func TestPrve2FA(t *testing.T) {
	x, f, _ := pripravene(t)
	f.fronta = []map[string]any{{"typ": "technik", "meno": "Skusobny", "totp": "nie"}, {"typ": "totp_nastav", "uri": "otpauth://totp/FDC:Skusobny?secret=JBSWY3DPEHPK3PXP&issuer=FDC"}}
	x.krok()
	if v := x.pohlad(); !strings.HasPrefix(v.QR, "data:image/png;base64,") || v.Tajomstvo != "JBSWY3DPEHPK3PXP" {
		t.Fatal(v)
	}
	if x.totp("12 34") == nil || x.totp("123 456") != nil || f.posledna()["kod"] != "123456" {
		t.Fatal("kód")
	}
	f.fronta = []map[string]any{{"typ": "totp_ok", "zalozne": []string{"AAAAA11111"}}}
	x.krok()
	if v := x.pohlad(); v.QR != "" || v.Tajomstvo != "" || v.Totp != "ano" || len(v.Zalozne) != 1 {
		t.Fatal(v)
	}
	x.kodyMam()
	if x.pohlad().Zalozne != nil {
		t.Fatal("kódy sa ukazujú raz")
	}
}

func TestPristup(t *testing.T) {
	x, f, sp := pripravene(t)
	ok := map[string]any{"typ": "pristup_ok", "pre": "z1", "ajkadesk": "123456789", "heslo": heslo, "plati_s": 120}
	ziadost := map[string]any{"typ": "pristup_ziadost", "uuid": "z1", "praca": 12, "firma": "Skúška s. r. o.", "pocitac": "PC", "hostname": "PC1", "kod_treba": true}
	otvorene := 0
	x.ukaz = func() { otvorene++ }
	f.fronta = []map[string]any{ok, ziadost, ok}
	x.krok()
	if len(*sp) != 0 || otvorene != 1 {
		t.Fatal("heslo bez potvrdenia tu nesmie nič otvoriť", *sp, otvorene)
	}
	if x.potvrd("z1", "12") == nil || x.potvrd("ina", "123456") == nil {
		t.Fatal("zlé potvrdenie prešlo")
	}
	if err := x.potvrd("z1", "000000"); err != nil {
		t.Fatal(err)
	}
	f.fronta = []map[string]any{{"typ": "pristup_stav", "pre": "z1", "stav": "zly_kod", "text": "Kód nesedí."}, ok}
	x.krok()
	if len(*sp) != 0 || x.pohlad().Ziadosti[0].Stav != "zly_kod" {
		t.Fatal("po zlom kóde")
	}
	if err := x.potvrd("z1", "123456"); err != nil || f.posledna()["pre"] != "z1" || f.posledna()["kod"] != "123456" {
		t.Fatal(err)
	}
	f.fronta = []map[string]any{ok, ok}
	x.krok()
	if len(*sp) != 1 || (*sp)[0] != "123456789 "+heslo {
		t.Fatal(*sp)
	}
	if b, _ := json.Marshal(x.pohlad()); strings.Contains(string(b), heslo) {
		t.Fatal("heslo v okne")
	}
	if !x.pracuje() || x.zabudni() == nil {
		t.Fatal("počas prístupu sa spárovanie nesmie zrušiť")
	}
	if err := x.skonci("z1"); err != nil || f.posledna()["typ"] != "pristup_hotovo" || x.pracuje() {
		t.Fatal(err)
	}
}

func TestZleUdajeAChyba(t *testing.T) {
	for _, u := range [][2]string{{"--config", heslo}, {"123 456 789", heslo}, {"123456789", "x\" --y"}, {"", ""}} {
		x, f, sp := pripravene(t)
		f.fronta = []map[string]any{{"typ": "pristup_ziadost", "uuid": "z", "kod_treba": false}}
		x.krok()
		if err := x.potvrd("z", ""); err != nil {
			t.Fatal(err)
		}
		f.fronta = []map[string]any{{"typ": "pristup_ok", "pre": "z", "ajkadesk": u[0], "heslo": u[1]}}
		x.krok()
		if len(*sp) != 0 || x.pohlad().Ziadosti[0].Stav != "koniec" {
			t.Fatal(u)
		}
	}
	x, f, _ := pripravene(t)
	x.pripoj = func(string, string) error { return errors.New("na tomto počítači nie je AjkaDesk") }
	f.fronta = []map[string]any{{"typ": "pristup_ziadost", "uuid": "z", "kod_treba": false}}
	x.krok()
	x.potvrd("z", "")
	f.fronta = []map[string]any{{"typ": "pristup_ok", "pre": "z", "ajkadesk": "123456789", "heslo": heslo}}
	x.krok()
	if f.posledna()["typ"] != "pristup_hotovo" || x.pohlad().Ziadosti[0].Text != "Na tomto počítači nie je AjkaDesk." {
		t.Fatal(f.posledna(), x.pohlad().Ziadosti[0])
	}
}

func TestOkno(t *testing.T) {
	x, _, _ := pripravene(t)
	o := &okno{t: x, token: "tajne", addr: "127.0.0.1:5", konci: make(chan struct{}, 1)}
	c := o.cesty()
	skus := func(m, cesta, host, token, origin string) int {
		r := httptest.NewRequest(m, "http://"+host+cesta, strings.NewReader("{}"))
		if token != "" {
			r.Header.Set("X-Token", token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		return w.Code
	}
	a := "127.0.0.1:5"
	for _, q := range []struct {
		m, c, h, t, o string
		kod           int
	}{{"POST", "/stav", a, "tajne", "http://" + a, 200}, {"POST", "/stav", a, "", "", 403}, {"POST", "/stav?t=tajne", a, "", "", 403}, {"POST", "/stav", "zly.example", "tajne", "", 403}, {"POST", "/stav", a, "tajne", "http://zly.example", 403}, {"GET", "/?t=tajne", a, "", "", 200}, {"GET", "/", a, "", "", 403}, {"GET", "/stav", a, "tajne", "", 404}} {
		if k := skus(q.m, q.c, q.h, q.t, q.o); k != q.kod {
			t.Error(q, k)
		}
	}
}
