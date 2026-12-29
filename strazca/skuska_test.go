package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// Vymyslený počítač: drží si, čo je nainštalované, a vie zlyhať na zvolenom mieste.
type falosny struct {
	ajka, idAjka, idRust string
	ajkaBezi, potvrdene  bool
	rust                 StavRustDesk
	spojenie, bezServera bool
	vypnuta, zmazany     bool
	zla                  map[string]string // verzia -> chyba: instalacia, server, id, sluzba, spadne
	padni                string            // krok, pri ktorom „vypadne prúd“
	t                    time.Time
	kroky                []string
	zalohy               map[string]string
	instalovana          time.Time
}

type vypadok struct{}

func (f *falosny) krok(k string) {
	f.kroky = append(f.kroky, k)
	if f.padni == k {
		f.padni = ""
		panic(vypadok{})
	}
}
func (f *falosny) AjkaDesk() (string, bool) {
	if f.zla[f.ajka] == "spadne" && f.t.Sub(f.instalovana) > 10*time.Second {
		f.ajkaBezi = false
	}
	return f.ajka, f.ajka != "" && f.ajkaBezi
}
func (f *falosny) RustDesk() StavRustDesk      { return f.rust }
func (f *falosny) VypnutaClovekom(string) bool { return f.vypnuta }
func (f *falosny) PrebiehaSpojenie() bool      { return f.spojenie }
func (f *falosny) ServerDostupny() bool        { return !f.bezServera }
func (f *falosny) ID(p string) string {
	if p == "RustDesk" {
		return f.idRust
	}
	return f.idAjka
}
func (f *falosny) Zastav(p string) error {
	f.krok("zastav " + p)
	if p == "AjkaDesk" {
		f.ajkaBezi = false
	}
	return nil
}
func (f *falosny) Spusti(p string) error {
	f.krok("spusti " + p)
	if f.zmazany {
		return errors.New("súbor sa nenašiel")
	}
	f.ajkaBezi = true
	return nil
}
func (f *falosny) VypniRustDesk() error { f.rust = VypnutyRustDesk; f.krok("vypni"); return nil }
func (f *falosny) ZapniRustDesk() error { f.krok("zapni"); f.rust = NasRustDesk; return nil }
func (f *falosny) Zalohuj(p, kam string) error {
	f.krok("zalohuj")
	os.MkdirAll(kam, 0o700)
	f.zalohy = map[string]string{p: f.ID(p)}
	return nil
}
func (f *falosny) Obnov(p, z string) error {
	if id, ok := f.zalohy[p]; ok && p == "AjkaDesk" {
		f.idAjka = id
	}
	f.krok("obnov")
	return nil
}
func (f *falosny) PrenesNastavenia() error { f.idAjka = f.idRust; f.krok("prenes"); return nil }
func (f *falosny) PripravOverenie() error  { f.potvrdene = false; return nil }
func (f *falosny) ServerPotvrdil() bool    { return f.potvrdene }
func (f *falosny) Instaluj(msi string) error {
	v := strings.TrimSuffix(msi[strings.LastIndex(msi, "AjkaDesk-")+9:], "-x86_64.msi")
	if f.zla[v] == "instalacia" {
		return errors.New("msiexec 1603")
	}
	if f.ajka != "" && novsia(f.ajka, v) {
		return errors.New("staršia cez novšiu nejde")
	}
	f.ajka, f.ajkaBezi, f.potvrdene, f.instalovana = v, f.zla[v] != "sluzba", f.zla[v] != "server", f.t
	if f.idAjka == "" || f.zla[v] == "id" {
		f.idAjka = "999999999"
	}
	f.krok("instaluj")
	return nil
}
func (f *falosny) Odinstaluj(string) error {
	f.krok("odinstaluj")
	f.ajka, f.ajkaBezi = "", false
	return nil
}
func (f *falosny) OdstranRustDesk() error { f.krok("odstran"); f.rust = ZiadnyRustDesk; return nil }
func (f *falosny) Teraz() time.Time       { return f.t }
func (f *falosny) Cakaj(d time.Duration)  { f.t = f.t.Add(d) }

func novy(t *testing.T, f *falosny) *Strazca {
	d := t.TempDir()
	if f.t.IsZero() {
		f.t = time.Date(2027, 1, 5, 10, 0, 0, 0, time.Local)
	}
	s := &Strazca{p: f, dir: d, stav: &Stav{}}
	s.uloz = func() error { return ulozJSON(cesta(d, "stav.json"), s.stav) }
	s.stiahni = func(m Manifest, x Subor, kam string) error { return os.WriteFile(kam, []byte(m.Verzia), 0o600) }
	return s
}

func mani(v string) *Manifest { return &Manifest{Verzia: v, Msi: Subor{Sha256: sucet([]byte(v))}} }

// nieBezPristupu je hlavné pravidlo: počítač musí mať vždy bežiaci AjkaDesk alebo zapnutý RustDesk.
func nieBezPristupu(t *testing.T, f *falosny) {
	t.Helper()
	if _, b := f.AjkaDesk(); !b && f.rust != NasRustDesk {
		t.Fatalf("počítač ostal bez vzdialeného prístupu: %+v", f)
	}
}

// poVypadku načíta stav z disku ako nový beh.
func poVypadku(s *Strazca) {
	st := &Stav{}
	nacitajJSON(cesta(s.dir, "stav.json"), st)
	s.stav = st
}

func beziacich(f func()) (vypadlo bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(vypadok); !ok {
				panic(r)
			}
			vypadlo = true
		}
	}()
	f()
	return
}

func TestPrechodZRustDesku(t *testing.T) {
	f := &falosny{rust: NasRustDesk, idRust: "123456789"}
	s := novy(t, f)
	if err := s.Cyklus(mani("1.5.5-1"), ""); err != nil {
		t.Fatal(err)
	}
	if f.idAjka != "123456789" || f.rust != VypnutyRustDesk || s.stav.Verzia != "1.5.5-1" || s.stav.Vysledok != "aktualizovane" {
		t.Fatalf("%+v %+v", f, s.stav)
	}
	f.t = f.t.Add(13 * 24 * time.Hour)
	s.Cyklus(mani("1.5.5-1"), "")
	if f.rust != VypnutyRustDesk {
		t.Fatal("RustDesk odstránený priskoro")
	}
	f.t = f.t.Add(2 * 24 * time.Hour)
	s.Cyklus(mani("1.5.5-1"), "")
	if f.rust != ZiadnyRustDesk {
		t.Fatal("RustDesk sa po dvoch týždňoch neodstránil")
	}
}

func TestChybaPriPrechodeVratiRustDesk(t *testing.T) {
	for _, z := range []string{"instalacia", "server", "id", "sluzba", "spadne"} {
		f := &falosny{rust: NasRustDesk, idRust: "123456789", zla: map[string]string{"1.5.5-1": z}}
		s := novy(t, f)
		if err := s.Cyklus(mani("1.5.5-1"), ""); err == nil {
			t.Fatal(z, "bez chyby")
		}
		if f.rust != NasRustDesk || f.ajka != "" || s.stav.Vysledok != "vratene" || s.stav.Prebieha != "" {
			t.Fatalf("%s: %+v %+v", z, f, s.stav)
		}
		s.Cyklus(mani("1.5.5-1"), "")
		n := len(f.kroky)
		s.Cyklus(mani("1.5.5-1"), "")
		if len(f.kroky) != n {
			t.Fatal(z, "tretí pokus sa nemal začať")
		}
		nieBezPristupu(t, f)
		if err := s.Cyklus(mani("1.5.6-1"), ""); err != nil || f.ajka != "1.5.6-1" {
			t.Fatal(z, "opravená verzia sa má skúsiť", err)
		}
	}
}

func TestAktualizaciaANavrat(t *testing.T) {
	for _, z := range []string{"", "instalacia", "server", "id", "sluzba", "spadne"} {
		f := &falosny{rust: NasRustDesk, idRust: "123456789", zla: map[string]string{"1.5.6-1": z}}
		s := novy(t, f)
		if err := s.Cyklus(mani("1.5.5-1"), ""); err != nil {
			t.Fatal(err)
		}
		err := s.Cyklus(mani("1.5.6-1"), "")
		chcem := "1.5.6-1"
		if z != "" {
			chcem = "1.5.5-1"
		}
		if (err != nil) != (z != "") || f.ajka != chcem || s.stav.Verzia != chcem || f.idAjka != "123456789" || !f.ajkaBezi {
			t.Fatalf("%q: %v %+v %+v", z, err, f, s.stav)
		}
	}
}

func TestVypadokPruduKdekolvek(t *testing.T) {
	for _, krok := range []string{"vypni", "zalohuj", "prenes", "instaluj"} {
		f := &falosny{rust: NasRustDesk, idRust: "123456789", padni: krok}
		s := novy(t, f)
		if !beziacich(func() { s.Cyklus(mani("1.5.5-1"), "") }) {
			t.Fatal(krok, "nevypadlo")
		}
		poVypadku(s)
		s.Obnova()
		nieBezPristupu(t, f)
		if f.ajka == "" && f.rust != NasRustDesk {
			t.Fatal(krok)
		}
	}
	for _, krok := range []string{"zastav AjkaDesk", "zalohuj", "instaluj"} {
		f := &falosny{rust: NasRustDesk, idRust: "123456789"}
		s := novy(t, f)
		s.Cyklus(mani("1.5.5-1"), "")
		f.padni = krok
		if !beziacich(func() { s.Cyklus(mani("1.5.6-1"), "") }) {
			t.Fatal(krok, "nevypadlo")
		}
		poVypadku(s)
		s.Obnova()
		if _, b := f.AjkaDesk(); !b || f.idAjka != "123456789" {
			t.Fatalf("%s: %+v %+v", krok, f, s.stav)
		}
	}
	for _, krok := range []string{"odinstaluj", "obnov", "instaluj"} {
		f := &falosny{rust: NasRustDesk, idRust: "123456789", zla: map[string]string{"1.5.6-1": "sluzba"}}
		s := novy(t, f)
		s.Cyklus(mani("1.5.5-1"), "")
		if krok != "instaluj" {
			f.padni = krok
		}
		beziacich(func() { s.Cyklus(mani("1.5.6-1"), "") })
		poVypadku(s)
		s.Obnova()
		if f.ajka != "1.5.5-1" || !f.ajkaBezi || f.idAjka != "123456789" {
			t.Fatalf("návrat %s: %+v %+v", krok, f, s.stav)
		}
	}
}

// Po výpadku pred zálohou sa nesmie použiť záloha z minulej aktualizácie (staré heslo, staré ID).
func TestStaraZalohaSaNepouzije(t *testing.T) {
	f := &falosny{rust: NasRustDesk, idRust: "123456789"}
	s := novy(t, f)
	s.Cyklus(mani("1.5.5-1"), "")
	s.Cyklus(mani("1.5.6-1"), "")
	f.idAjka = "777777777"
	f.padni = "zastav AjkaDesk"
	beziacich(func() { s.Cyklus(mani("1.5.7-1"), "") })
	if _, err := os.Stat(s.zaloha()); err == nil {
		t.Fatal("stará záloha ostala")
	}
}

func TestNicNemeni(t *testing.T) {
	for meno, f := range map[string]*falosny{
		"cudzi server": {rust: CudziRustDesk, idRust: "1"},
		"spojenie":     {rust: NasRustDesk, idRust: "123456789", spojenie: true},
		"bez servera":  {rust: NasRustDesk, idRust: "123456789", bezServera: true},
		"bez id":       {rust: NasRustDesk},
	} {
		s := novy(t, f)
		s.Cyklus(mani("1.5.5-1"), "")
		if len(f.kroky) != 0 {
			t.Fatal(meno, f.kroky)
		}
	}
}

func TestStarsiaVerziaSaOdmietne(t *testing.T) {
	f := &falosny{rust: NasRustDesk, idRust: "123456789"}
	s := novy(t, f)
	s.Cyklus(mani("1.5.6-1"), "")
	s.Cyklus(mani("1.5.5-1"), "")
	if f.ajka != "1.5.6-1" {
		t.Fatal(f.ajka)
	}
	f.ajka = "" // niekto odinštaloval
	if err := s.Cyklus(mani("1.5.5-1"), ""); err == nil || f.ajka != "" {
		t.Fatal("prijal staršiu verziu")
	}
}

func TestNavratNaPokyn(t *testing.T) {
	f := &falosny{rust: NasRustDesk, idRust: "123456789"}
	s := novy(t, f)
	s.Cyklus(mani("1.5.5-1"), "")
	s.Cyklus(mani("1.5.6-1"), "")
	for i := 0; i < 3; i++ { // pokyn chodí pri každom behu
		if err := s.Cyklus(mani("1.5.6-1"), "1.5.6-1"); err != nil {
			t.Fatal(err)
		}
	}
	if f.ajka != "1.5.5-1" || f.rust != VypnutyRustDesk || s.stav.Vysledok == "zlyhala" && s.stav.Verzia != "1.5.5-1" {
		t.Fatalf("%+v %+v", f, s.stav)
	}
	// Prvá verzia sa vracia na RustDesk.
	if err := s.Cyklus(nil, "1.5.5-1"); err != nil || f.rust != NasRustDesk || f.ajka != "" {
		t.Fatalf("%v %+v", err, f)
	}
}

func TestSpustiZastavenuSluzbu(t *testing.T) {
	f := &falosny{rust: NasRustDesk, idRust: "123456789"}
	s := novy(t, f)
	s.Cyklus(mani("1.5.5-1"), "")
	f.ajkaBezi = false
	s.Cyklus(nil, "")
	if !f.ajkaBezi || s.stav.Vysledok != "opravene" {
		t.Fatal(s.stav)
	}
}

func TestVypnutaClovekomIbaNaPovolenie(t *testing.T) {
	f := &falosny{rust: NasRustDesk, idRust: "123456789", vypnuta: true}
	s := novy(t, f)
	s.Cyklus(mani("1.5.5-1"), "")
	if len(f.kroky) != 0 || f.ajka != "" || s.stav.Vysledok != "vypnuta" {
		t.Fatal(f.kroky, s.stav)
	}
	s.zapni = true
	s.Cyklus(mani("1.5.5-1"), "")
	if f.ajka != "1.5.5-1" || !f.ajkaBezi || f.idAjka != "123456789" {
		t.Fatal(f.kroky, s.stav)
	}
	// Neskôr vypnutá služba AjkaDesku tiež čaká na povolenie, ani novú verziu nedostane.
	f.ajkaBezi, s.zapni, f.kroky = false, false, nil
	s.Cyklus(mani("1.5.6-1"), "")
	if len(f.kroky) != 0 || f.ajkaBezi || s.stav.Vysledok != "vypnuta" {
		t.Fatal(f.kroky, s.stav)
	}
}

func paru(t *testing.T) (*rsa.PrivateKey, Kluc) {
	k, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	v, err := nacitajKluc(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: d}))
	if err != nil {
		t.Fatal(err)
	}
	return k, v
}

func podpis(k *rsa.PrivateKey, m []byte) []byte {
	h := sha256.Sum256(append([]byte(kontext), m...))
	p, _ := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, h[:])
	return p
}

func platny(v string) Manifest {
	return Manifest{Schema: 1, Verzia: v, Povod: zdrojVydani + "v" + v + "/", Msi: Subor{"AjkaDesk-" + v + "-x86_64.msi", 3, sucet([]byte("msi"))}, Strazca: Subor{"AjkaDesk-strazca.exe", 3, sucet([]byte("exe"))}}
}

func TestPodpis(t *testing.T) {
	k, v := paru(t)
	cudzi, _ := paru(t)
	m, _ := json.Marshal(platny("1.5.5-1"))
	if _, err := over(m, podpis(k, m), []Kluc{v}, nil); err != nil {
		t.Fatal(err)
	}
	zle := append([]byte{}, m...)
	zle[len(zle)-3] ^= 1
	bezKontextu := sha256.Sum256(m)
	p2, _ := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, bezKontextu[:])
	iny := platny("1.5.5-1")
	iny.Povod = "https://example.com/v1.5.5-1/"
	mi, _ := json.Marshal(iny)
	cesta := platny("1.5.5-1")
	cesta.Msi.Meno = `..\zle.msi`
	mc, _ := json.Marshal(cesta)
	for n, x := range map[string][2][]byte{"cudzí kľúč": {m, podpis(cudzi, m)}, "zmenený": {zle, podpis(k, m)}, "bez hlavičky": {m, p2}, "prázdny": {m, nil}, "iná adresa": {mi, podpis(k, mi)}, "iný názov": {mc, podpis(k, mc)}} {
		if _, err := over(x[0], x[1], []Kluc{v}, nil); err == nil {
			t.Fatal(n, "prešiel")
		}
	}
	if _, err := over(m, podpis(k, m), []Kluc{v}, map[string]bool{v.Odtlacok: true}); err == nil {
		t.Fatal("zrušený kľúč prešiel")
	}
	if _, err := over(m, podpis(k, m), nil, nil); err == nil {
		t.Fatal("bez kľúčov prešiel")
	}
}

func TestSpojenieSHelpDeskom(t *testing.T) {
	n := Nastavenie{ID: strings.Repeat("ab", 16), Kluc: strings.Repeat("01", 32), Server: "srv"}
	podvrh := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		k := []byte(strings.Repeat("\x01", 32))
		if r.Header.Get("X-Fdc-Podpis") != mac(k, "plan|"+n.ID+"|"+r.Header.Get("X-Fdc-Cas")+"|"+sucet(b)) {
			w.WriteHeader(404)
			return
		}
		o := []byte(`{"manifest":"","podpis":"","navrat_z":"1.5.5-1"}`)
		p := mac(k, "odpoved|"+r.Header.Get("X-Fdc-Podpis")+"|"+sucet(o))
		if podvrh {
			o = []byte(`{"navrat_z":"9.9.9-1"}`)
		}
		w.Header().Set("X-Fdc-Podpis", p)
		w.Write(o)
	}))
	defer srv.Close()
	n.HelpDesk = srv.URL
	p, err := spytajSa(n, Hlasenie{})
	if err != nil || p.NavratZ != "1.5.5-1" {
		t.Fatal(p, err)
	}
	podvrh = true
	if _, err := spytajSa(n, Hlasenie{}); err == nil {
		t.Fatal("podvrhnutá odpoveď prešla")
	}
	z := n
	z.Kluc = strings.Repeat("02", 32)
	if _, err := spytajSa(z, Hlasenie{}); err == nil {
		t.Fatal("zlý kľúč prešiel")
	}
}

func TestStiahnutie(t *testing.T) {
	telo := "msi"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, telo) }))
	defer srv.Close()
	kam := cesta(t.TempDir(), "a.msi")
	m := platny("1.5.5-1")
	if err := stiahniSubor(srv.URL, m.Msi, kam); err != nil {
		t.Fatal(err)
	}
	telo = "zle"
	os.Remove(kam)
	if err := stiahniSubor(srv.URL, m.Msi, kam); err == nil {
		t.Fatal("zlý odtlačok prešiel")
	}
	if _, err := os.Stat(kam); err == nil {
		t.Fatal("zlý súbor ostal na disku")
	}
}

func TestToml(t *testing.T) {
	a := "enc_id = 'x'\nkey_confirmed = true\n\n[keys_confirmed]\n\"srv.example\" = true\n[ine]\nx = true\n"
	b := bezPotvrdenia(a)
	if hodnotaToml(b, "key_confirmed") != "false" || strings.Count(b, "true") != 1 || !strings.Contains(b, "x = true") {
		t.Fatal(b)
	}
	if hodnotaToml("[options]\ncustom-rendezvous-server = 'FDCS2.ddns.net'\n", "custom-rendezvous-server") != "fdcs2.ddns.net" {
		t.Fatal("server")
	}
	for _, n := range []string{"\n", "\r\n"} {
		if z := bezZastavenia("[options]" + n + "stop-service = 'Y'" + n + "'stop-service' = \"Y\"" + n + "key = 'k'" + n); z != "[options]"+n+"key = 'k'"+n {
			t.Fatalf("%q", z)
		}
	}
}

func TestPovolZnova(t *testing.T) {
	d := t.TempDir()
	if err := povolZnova(d); err != nil {
		t.Fatal(err)
	}
	ulozJSON(cesta(d, "stav.json"), &Stav{Zakazane: map[string]bool{"1.5.5-1": true}, Najvyssia: "1.5.5-1"})
	os.WriteFile(cesta(d, "rucny-navrat"), nil, 0o600)
	if err := povolZnova(d); err != nil {
		t.Fatal(err)
	}
	st := &Stav{}
	nacitajJSON(cesta(d, "stav.json"), st)
	if _, err := os.Stat(cesta(d, "rucny-navrat")); err == nil || len(st.Zakazane) != 0 || st.Najvyssia != "1.5.5-1" {
		t.Fatal("zákaz sa mal zrušiť a ostatný stav ostať")
	}
}

// Antivírus zmazal AjkaDesk: kým je RustDesk odložený, počítač sa naň vráti. Bez neho sa iba hlási chyba.
func TestZmazanyAntivirusom(t *testing.T) {
	f := &falosny{rust: NasRustDesk, idRust: "123456789"}
	s := novy(t, f)
	s.Cyklus(mani("1.5.5-1"), "")
	s.Cyklus(mani("1.5.6-1"), "")
	f.ajkaBezi, f.zmazany = false, true
	if s.Cyklus(mani("1.5.6-1"), ""); s.stav.Vysledok != "nebezi" || f.rust != VypnutyRustDesk {
		t.Fatal("po prvom raze sa ešte nevracia", s.stav)
	}
	poVypadku(s) // počíta sa aj cez reštart
	s.stav.NejdeSpustit = 1
	s.Cyklus(mani("1.5.6-1"), "")
	nieBezPristupu(t, f)
	if s.stav.Vysledok != "vratene" || !strings.Contains(s.stav.Text, "antivírus") || f.ajka != "" {
		t.Fatalf("%+v %+v", s.stav, f)
	}
	f = &falosny{ajka: "1.5.5-1", idAjka: "1", zmazany: true}
	s = novy(t, f)
	s.stav.Verzia = "1.5.5-1"
	for i := 0; i < 3; i++ {
		s.Cyklus(nil, "")
	}
	if s.stav.Vysledok != "nebezi" || f.ajka != "1.5.5-1" {
		t.Fatalf("%+v %+v", s.stav, f)
	}
}
