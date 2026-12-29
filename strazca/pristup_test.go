package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ajkadesk/strazca/obalka"
)

type vymysleny struct {
	otazka             string
	heslo, trvale      string
	zapnute, cm        bool
	zlyha              map[string]int
	t                  time.Time
	restarty           int
	zamok              bool
	pripraveny         error
	naDisku            func() StavPristupu
	nepoznamenaneHeslo bool
}

func (m *vymysleny) zle(co string) error {
	if m.zlyha[co] > 0 {
		m.zlyha[co]--
		return errors.New("vymyslená chyba " + co)
	}
	return nil
}
func (m *vymysleny) NastavHeslo(h string) error {
	if s := m.naDisku(); !s.Heslo || s.Pristup == "" {
		m.nepoznamenaneHeslo = true
	}
	m.heslo = h
	return m.zle("nastav")
}
func (m *vymysleny) ZrusHeslo() error {
	if err := m.zle("zrus"); err != nil {
		return err
	}
	m.heslo = ""
	return nil
}
func (m *vymysleny) VynutZrusenie() error {
	if err := m.zle("vynut"); err != nil {
		return err
	}
	m.heslo = ""
	return nil
}
func (m *vymysleny) Restart() error { m.restarty++; m.cm = false; return m.zle("restart") }
func (m *vymysleny) Zapni(port int) (map[string]string, error) {
	if port == 0 {
		return map[string]string{"password": m.trvale}, nil
	}
	m.heslo, m.zapnute = "", true
	return nil, m.zle("zapni")
}
func (m *vymysleny) Vypni(u map[string]string) error {
	if err := m.zle("vypni"); err != nil {
		return err
	}
	m.heslo, m.zapnute = u["password"], false
	return nil
}
func (m *vymysleny) Sedi(int) bool         { return m.zapnute }
func (m *vymysleny) Spytaj(x string) error { m.otazka = x; return m.zle("suhlas") }
func (m *vymysleny) Pripraveny() error     { return m.pripraveny }
func (m *vymysleny) Spojenie() bool        { return m.cm }
func (m *vymysleny) Hodiny() time.Time     { return m.t }
func (m *vymysleny) Zamkni() (func(), error) {
	if m.zamok {
		return nil, errors.New("zamknuté")
	}
	m.zamok = true
	return func() { m.zamok = false }, nil
}

const jh = "Abcdefghijklmnopqrstuvwx"

type skuska struct {
	*Pristup
	m    *vymysleny
	disk StavPristupu
	t    *testing.T
	z    strings.Builder
}

func nova(t *testing.T) *skuska {
	s := &skuska{t: t, m: &vymysleny{heslo: "trvale", trvale: "trvale", zlyha: map[string]int{}, t: time.Now()}}
	s.start(StavPristupu{Port: 5000, Povolenie: &Povolenie{Cislo: 1, Do: s.m.t.Unix() + 86400}})
	return s
}

// start je nový beh strážcu nad tým, čo je na disku.
func (s *skuska) start(d StavPristupu) {
	st := d
	s.disk = d
	s.m.naDisku = func() StavPristupu { return s.disk }
	s.Pristup = novyPristup(s.m, &st, func() error {
		s.disk = st
		if b, _ := json.Marshal(st); strings.Contains(string(b), jh) {
			s.t.Error("heslo sa zapísalo na disk")
		}
		return nil
	}, func(x string) {
		if strings.Contains(x, jh) {
			s.t.Error("heslo v zázname")
		}
	})
	s.teraz = s.m.Hodiny
	// Vymyslené overenie: "ok|číslo|režim". Skutočný podpis skúša TestPovoleniePodpis.
	s.over = func(m, _ string) (*Povolenie, error) {
		v := &Povolenie{Do: s.m.t.Unix() + 86400}
		if n, _ := fmt.Sscanf(m, "ok|%d|%d", &v.Cislo, &v.Rezim); n != 2 {
			return nil, errors.New("podpis povolenia nie je platný")
		}
		return v, nil
	}
	s.Start()
}

func (s *skuska) odpoved(js string) bool {
	s.t.Helper()
	var o OdpovedPristupu
	if err := json.Unmarshal([]byte(js), &o); err != nil {
		s.t.Fatal(err)
	}
	return s.Vykonaj(o)
}
func (s *skuska) hlas(cesta, js string) int {
	r := httptest.NewRequest("POST", "http://127.0.0.1:5000"+cesta, strings.NewReader(js))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Body.Len() > 0 && w.Code == 200 {
		s.t.Error("odpoveď AjkaDesku musí byť prázdna")
	}
	return w.Code
}
func (s *skuska) po(d time.Duration) { s.m.t = s.m.t.Add(d); s.Krok() }
func (s *skuska) je(stav, heslo string) {
	s.t.Helper()
	if s.st.Stav != stav || s.m.heslo != heslo {
		s.t.Fatalf("stav %q heslo %q, čakám %q %q (%s)", s.st.Stav, s.m.heslo, stav, heslo, s.text)
	}
	if s.m.zamok != s.aktivny() {
		s.t.Fatal("zámok nesedí so stavom")
	}
}

const zadanie = `{"povol":true,"nastav":{"pristup":"p1","heslo":"` + jh + `","plati_s":120}}`
const prihlaseny = `{"id":"1","conn_id":7,"peer":["123456789","Skusobny"],"type":0}`

func TestPristupCely(t *testing.T) {
	s := nova(t)
	if !s.odpoved(`{"povol":true}`) || s.m.heslo != "" || !s.st.Povoleny {
		t.Fatal("zapnutie má zrušiť trvalé heslo")
	}
	s.odpoved(zadanie)
	s.je("nastavene", jh)
	if s.m.nepoznamenaneHeslo {
		t.Fatal("poznámka na disku musí byť skôr než heslo")
	}
	// Pokus bez hesla nie je pripojenie.
	s.hlas("/api/audit/conn", `{"conn_id":6,"action":"new","ip":"1.2.3.4"}`)
	s.m.cm = true
	s.po(5 * time.Second)
	s.je("nastavene", jh)
	s.hlas("/api/audit/conn", prihlaseny)
	s.po(time.Second)
	s.je("pripojene", "")
	s.hlas("/api/audit/file", `{"peer_id":"123456789","path":"C:\\x","info":"{\"name\":\"Skusobny\",\"files\":[[\"a/b/faktura.pdf\",12]]}"}`)
	// Rovnaké zadanie sa druhý raz nenastaví.
	s.odpoved(zadanie)
	s.je("pripojene", "")
	for i := 0; i < 100; i++ {
		s.hlas("/api/heartbeat", `{"conns":[7]}`)
		s.po(3 * time.Second)
	}
	s.je("pripojene", "")
	s.hlas("/api/heartbeat", `{}`)
	s.hlas("/api/heartbeat", `{}`)
	s.po(time.Second)
	s.je("zrusene", "")
	o := s.otazka()
	var d []string
	for _, u := range o.Udalosti {
		d = append(d, u.Druh+":"+u.Nazov+":"+u.PeerMeno+":"+u.Pristup)
	}
	if strings.Join(d, " ") != "zaciatok::Skusobny:p1 subor:faktura.pdf:Skusobny:p1 koniec::Skusobny:p1" {
		t.Fatal(d)
	}
	b, _ := json.Marshal(map[string]any{"udalosti_ok": []string{o.Udalosti[0].ID, o.Udalosti[1].ID}})
	s.odpoved(string(b))
	if len(s.otazka().Udalosti) != 1 {
		t.Fatal("potvrdené udalosti sa majú zahodiť")
	}
	s.m.cm = false
	s.odpoved(`{"povol":false}`)
	if s.m.heslo != "trvale" || s.st.Povoleny || s.st.Ulozene != nil {
		t.Fatal("vypnutie má vrátiť trvalé heslo")
	}
}

func TestVyprsanie(t *testing.T) {
	for meno, posun := range map[string]func(*skuska){
		"čas": func(s *skuska) { s.po(119 * time.Second); s.je("nastavene", jh); s.po(time.Second) },
		"hodiny späť": func(s *skuska) { // plynúci čas beží ďalej, nástenný skočil dozadu
			s.od = s.od.Round(0).Add(time.Hour)
			s.po(time.Second)
		},
		"dlhá platnosť": func(s *skuska) { s.po(platiMax) },
	} {
		s := nova(t)
		s.odpoved(`{"povol":true}`)
		s.odpoved(strings.Replace(zadanie, "120", "99999", 1))
		posun(s)
		if s.st.Stav != "vyprsane" || s.m.heslo != "" {
			t.Fatal(meno, s.st.Stav)
		}
	}
	s := nova(t)
	s.odpoved(zadanie)
	s.m.cm = true
	s.po(platiMax)
	s.je("vyprsane", "")
	if s.m.restarty != 1 {
		t.Fatal("spojenie bez záznamu musí skončiť")
	}
}

func TestZrusAOdpoj(t *testing.T) {
	s := nova(t)
	s.odpoved(zadanie)
	s.hlas("/api/audit/conn", prihlaseny)
	s.po(time.Second)
	if !s.odpoved(`{"odpoj":true,"nastav":{"pristup":"p2","heslo":"` + jh + `","plati_s":60}}`) {
		t.Fatal("výsledok treba hlásiť hneď")
	}
	s.je("zrusene", "")
	if s.m.restarty != 1 {
		t.Fatal("odpojenie má ukončiť spojenie")
	}
	s.odpoved(`{"zrus":["neznamy"]}`)
	if o := s.otazka(); o.Pristup != "neznamy" || o.Stav != "zrusene" {
		t.Fatal(o)
	}
	if o := s.otazka(); o.Pristup != "p1" {
		t.Fatal(o)
	}
	// Technik sa pripojil v tej istej chvíli, ako sa prístup rušil: aj tak ho to odpojí.
	s = nova(t)
	s.odpoved(zadanie)
	s.odpoved(`{"zrus":["p1"]}`)
	s.je("zrusene", "")
	if s.m.restarty != 1 {
		t.Fatal("rušenie musí spojenie vylúčiť")
	}
}

func TestVypadok(t *testing.T) {
	s := nova(t)
	s.odpoved(zadanie)
	s.m.zamok = false
	s.start(s.disk) // pád a nový štart
	s.je("vyprsane", "")
	s.odpoved(zadanie)
	s.je("vyprsane", "") // to isté zadanie po páde znova neožije

	s = nova(t)
	s.odpoved(zadanie)
	s.hlas("/api/audit/conn", prihlaseny)
	s.po(time.Second)
	s.m.zamok, s.m.cm = false, true
	s.start(s.disk)
	s.je("pripojene", "")
	s.m.cm = false
	s.po(time.Minute)
	s.je("zrusene", "")

	// Pád uprostred zapínania: pôvodné heslo sa vráti.
	s = nova(t)
	s.m.zamok = false
	s.m.heslo, s.m.zapnute = "", true
	s.start(StavPristupu{Port: 5000, Povolenie: s.disk.Povolenie, Zapina: true, Ulozene: map[string]string{"password": "trvale"}})
	if s.m.heslo != "trvale" || s.disk.Zapina {
		t.Fatal("návrat po páde")
	}
}

func TestChyby(t *testing.T) {
	s := nova(t)
	s.odpoved(`{"povol":true}`)
	s.m.zlyha["nastav"] = 1
	s.odpoved(zadanie)
	s.je("chyba", "")

	s = nova(t)
	s.odpoved(zadanie)
	s.m.zlyha["zrus"], s.m.zlyha["vynut"] = 3, 1
	s.po(platiMax)
	if s.st.Stav != "chyba" || !s.st.Heslo {
		t.Fatal("nezrušené heslo sa nesmie zabudnúť")
	}
	s.po(time.Second)
	if s.m.heslo != "" || s.st.Heslo {
		t.Fatal("rušenie sa musí skúšať ďalej")
	}

	s = nova(t)
	s.m.zlyha["zapni"] = 1
	s.odpoved(`{"povol":true}`)
	if s.st.Povoleny || s.m.heslo != "trvale" {
		t.Fatal("neúspešné zapnutie má všetko vrátiť")
	}
	s.odpoved(`{"nastav":{"pristup":"p1","heslo":"` + jh + `","plati_s":60}}`)
	s.je("chyba", "trvale")

	s = nova(t)
	s.m.pripraveny = errors.New("službu vypol človek")
	s.odpoved(zadanie)
	if s.st.Povoleny || s.m.heslo != "trvale" {
		t.Fatal("vypnutú službu nesmie zapnúť")
	}

	s = nova(t)
	s.odpoved(`{"povol":true}`)
	s.m.zamok = true // beží aktualizácia
	s.odpoved(zadanie)
	if s.st.Stav != "chyba" || s.m.heslo != "" {
		t.Fatal(s.st.Stav)
	}
	s.m.zamok = false
	// Návrat verzie obnovil trvalé heslo.
	s.m.heslo, s.m.zapnute = "trvale", false
	s.po(sediKazdych)
	if s.m.heslo != "" || !s.m.zapnute {
		t.Fatal("nastavenia sa majú opraviť")
	}
	s.odpoved(`{"nastav":{"pristup":"p5","heslo":"a\" & calc","plati_s":60}}`)
	s.je("chyba", "")
}

func TestMiestnyServer(t *testing.T) {
	s := nova(t)
	r := httptest.NewRequest("POST", "http://zly.example/api/audit/conn", strings.NewReader(prihlaseny))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 404 || len(s.udalosti) != 0 {
		t.Fatal("cudzí Host")
	}
	for _, x := range []string{"", "[]", `{"conn_id":1,"peer":5}`, `{"conn_id":{}}`} {
		s.hlas("/api/audit/conn", x)
		s.hlas("/api/audit/file", x)
		s.hlas("/api/heartbeat", x)
	}
}

func TestKanal(t *testing.T) {
	n := Nastavenie{ID: strings.Repeat("ab", 16), Kluc: strings.Repeat("07", 32)}
	kl := novyKanal(n).k
	druh := "ok"
	posun := int64(9000)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		cas, pod := r.Header.Get("X-Fdc-Cas"), r.Header.Get("X-Fdc-Podpis")
		if pod != obalka.Podpis(kl, "pristup|"+n.ID+"|"+cas+"|"+obalka.Sucet(b)) {
			t.Error("podpis otázky")
		}
		if _, _, err := obalka.Rozbal(kl, obalka.Hore, n.ID, b); err != nil {
			t.Error(err)
		}
		kod, js := 200, []byte(`{"povol":null,"dalsi_o":10}`)
		c := json.Number(cas)
		x, _ := c.Int64()
		if druh == "cas" && x < time.Now().Unix()+posun-120 {
			kod, js = 403, []byte(`{"cas":`+jsonCislo(time.Now().Unix()+posun)+`}`)
		}
		o := obalka.Zabal(kl, obalka.Dole, n.ID, js, nil)
		p := obalka.Podpis(kl, "pristup-odpoved|"+pod+"|"+obalka.Sucet(o))
		if druh == "falosna" {
			p = obalka.Podpis(kl, "pristup-odpoved|ina|"+obalka.Sucet(o))
		}
		if druh == "nic" {
			kod = 404
		}
		w.Header().Set("X-Fdc-Podpis", p)
		w.WriteHeader(kod)
		w.Write(o)
	}))
	defer h.Close()
	n.HelpDesk = h.URL
	k := novyKanal(n)
	if o, err := k.Opytaj(OtazkaPristupu{}); err != nil || o.DalsiO != 10 || o.Povol != nil {
		t.Fatal(o, err)
	}
	druh = "falosna"
	if _, err := k.Opytaj(OtazkaPristupu{}); err == nil {
		t.Fatal("odpoveď na inú otázku prešla")
	}
	druh = "nic"
	if _, err := k.Opytaj(OtazkaPristupu{}); !errors.Is(err, errVypnute) {
		t.Fatal(err)
	}
	druh = "cas"
	if _, err := k.Opytaj(OtazkaPristupu{}); !errors.Is(err, errCas) {
		t.Fatal(err)
	}
	if _, err := k.Opytaj(OtazkaPristupu{}); err != nil {
		t.Fatal("po oprave času má prejsť:", err)
	}
}

func jsonCislo(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestSuhlasNaObrazovke(t *testing.T) {
	z := strings.Replace(zadanie, `"plati_s"`, `"suhlas":"Technik FDC","plati_s"`, 1)
	s := nova(t)
	s.m.zlyha["suhlas"] = 1
	s.odpoved(z)
	s.je("chyba", "")
	if s.m.nepoznamenaneHeslo || s.m.otazka != "Technik FDC" {
		t.Fatal("bez súhlasu sa heslo nesmie nastaviť")
	}
	s = nova(t)
	s.odpoved(z)
	s.je("nastavene", jh)
}

func TestBezPovolenia(t *testing.T) {
	s := nova(t)
	s.m.zamok = false
	s.start(StavPristupu{Port: 5000})
	// Ovládnutý HelpDesk pošle čokoľvek, bez podpisu z Macu sa nič nezapne.
	for _, x := range []string{`{"povol":true}`, zadanie, `{"povolenie":{"m":"falosne","p":""},` + zadanie[1:]} {
		s.odpoved(x)
		if s.st.Povoleny || s.m.heslo != "trvale" || s.m.zapnute {
			t.Fatal("zaplo sa bez povolenia", x)
		}
	}
	if s.odpoved(`{"povol":true}`); s.otazka().Cislo != 0 || !strings.Contains(s.text, "povolenie") {
		t.Fatal(s.text)
	}
	s.odpoved(`{"povolenie":{"m":"ok|5|0","p":""},"povol":true}`)
	if !s.st.Povoleny || s.otazka().Cislo != 5 || s.disk.Povolenie == nil {
		t.Fatal("s povolením sa má zapnúť")
	}
}

func TestPovolenieOtazkuNevynecha(t *testing.T) {
	s := nova(t)
	s.odpoved(`{"povolenie":{"m":"ok|5|1","p":""},"povol":true}`)
	s.m.zlyha["suhlas"] = 1
	s.odpoved(zadanie) // HelpDesk o otázke mlčí, podpísané povolenie ju nariaďuje
	s.je("chyba", "")
	if s.m.otazka == "" {
		t.Fatal("človek pri počítači sa nespýtal")
	}
	// Staršie povolenie bez otázky už neprejde.
	s.odpoved(`{"povolenie":{"m":"ok|4|0","p":""}}`)
	s.odpoved(`{"povolenie":{"m":"ok|5|0","p":""}}`)
	if s.st.Povolenie.Rezim != rezimSOtazkou {
		t.Fatal("návrat k staršiemu povoleniu")
	}
}

func TestZakazAPlatnost(t *testing.T) {
	s := nova(t)
	s.odpoved(zadanie)
	s.hlas("/api/audit/conn", prihlaseny)
	s.po(time.Second)
	s.je("pripojene", "")
	s.odpoved(`{"povolenie":{"m":"ok|9|2","p":""}}`)
	if s.st.Stav != "zrusene" || s.m.restarty != 1 {
		t.Fatal("zákaz má ukončiť aj bežiace spojenie", s.st.Stav)
	}
	s.po(time.Second)
	if s.st.Povoleny || s.m.heslo != "trvale" || s.m.zamok || s.disk.Povolenie == nil || s.disk.Povolenie.Cislo != 9 {
		t.Fatal("po zákaze sa má prístup vypnúť a zákaz ostať zapísaný")
	}
	s.odpoved(`{"povolenie":{"m":"ok|8|0","p":""},"povol":true}`)
	if s.st.Povoleny {
		t.Fatal("staršie povolenie zrušilo zákaz")
	}

	s = nova(t)
	s.odpoved(`{"povol":true}`)
	s.po(25 * time.Hour) // platnosť skončila
	if s.st.Povoleny || s.m.heslo != "trvale" || s.m.zamok {
		t.Fatal("po uplynutí platnosti sa má prístup vypnúť")
	}
	s.odpoved(zadanie)
	if s.st.Povoleny || s.m.heslo != "trvale" {
		t.Fatal("uplynuté povolenie znova zaplo prístup")
	}
}

func TestPovoleniePodpis(t *testing.T) {
	k, v := paru(t)
	cudzi, _ := paru(t)
	id, iny := strings.Repeat("ab", 16), strings.Repeat("cd", 16)
	o := func(x string) string { return obalka.Sucet([]byte("pristup|" + x))[:32] }
	urob := func(k *rsa.PrivateKey, hl string, m string) (string, string) {
		h := sha256.Sum256([]byte(hl + m))
		p, _ := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, h[:])
		return base64.StdEncoding.EncodeToString([]byte(m)), base64.StdEncoding.EncodeToString(p)
	}
	dobre := `{"schema":1,"cislo":1000,"do":2000,"pocitace":{"` + o(id) + `":1}}`
	kl := []Kluc{v}
	m, p := urob(k, kontextPristup, dobre)
	if x, err := overPovolenie(m, p, id, kl, nil); err != nil || *x != (Povolenie{1000, 2000, 1}) {
		t.Fatal(x, err)
	}
	if _, err := overPovolenie(m, p, iny, kl, nil); err == nil {
		t.Fatal("cudzí počítač prešiel")
	}
	if _, err := overPovolenie(m, p, id, kl, map[string]bool{v.Odtlacok: true}); err == nil {
		t.Fatal("zrušený kľúč prešiel")
	}
	zle := map[string][2]string{}
	pridaj := func(n string, k *rsa.PrivateKey, hl, t string) { a, b := urob(k, hl, t); zle[n] = [2]string{a, b} }
	pridaj("cudzí kľúč", cudzi, kontextPristup, dobre)
	pridaj("hlavička verzie", k, kontext, dobre) // podpis vydania sa nedá použiť ako povolenie
	pridaj("dlhá platnosť", k, kontextPristup, strings.Replace(dobre, "2000", "99999999", 1))
	pridaj("režim", k, kontextPristup, strings.Replace(dobre, ":1}}", ":3}}", 1))
	pridaj("schéma", k, kontextPristup, strings.Replace(dobre, `"schema":1`, `"schema":2`, 1))
	zle["bez podpisu"] = [2]string{m, ""}
	for n, x := range zle {
		if _, err := overPovolenie(x[0], x[1], id, kl, nil); err == nil {
			t.Fatal(n, "prešiel")
		}
	}
}
