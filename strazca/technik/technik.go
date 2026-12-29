package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"rsc.io/qr"

	"ajkadesk/strazca/obalka"
)

type spojenie struct {
	Adresa string `json:"adresa"`
	ID     string `json:"id"`
	kluc   []byte // iba v Kľúčenke alebo cez DPAPI
}

type ziadost struct {
	ID       string `json:"id"`
	Praca    string `json:"praca"`
	Firma    string `json:"firma"`
	Pocitac  string `json:"pocitac"`
	Hostname string `json:"hostname"`
	KodTreba bool   `json:"kod_treba"`
	Stav     string `json:"stav"` // caka, overujem, zly_kod, nastavujem, otvoreny, pripojeny, koniec
	Text     string `json:"text"`
	potvrdil bool   // heslo sa použije iba na žiadosť, ktorú technik potvrdil v tomto okne
	zmena    time.Time
}

type pohlad struct {
	Chyba     string     `json:"chyba,omitempty"`
	Faza      string     `json:"faza"` // nove, caka, ok
	Adresa    string     `json:"adresa"`
	Meno      string     `json:"meno"`
	Totp      string     `json:"totp"` // "", ano, nie
	QR        string     `json:"qr,omitempty"`
	Tajomstvo string     `json:"tajomstvo,omitempty"`
	Zalozne   []string   `json:"zalozne,omitempty"`
	TotpText  string     `json:"totp_text,omitempty"`
	Spojenie  string     `json:"spojenie,omitempty"`
	Ziadosti  []*ziadost `json:"ziadosti"`
}

type technik struct {
	mu     sync.Mutex
	cesta  string
	s      *spojenie
	v      pohlad
	ahoj   bool
	http   *http.Client
	ukaz   func()
	pripoj func(id, heslo string) error
	uloz   func([]byte) error
	nacit  func() ([]byte, error)
	zmaz   func()
	odosli sync.Mutex
}

const adresaHelpDesku = "http://fdcs2.ddns.net:17462"

var (
	idTvar    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{5,31}$`) // pomlčka na začiatku by bola prepínač programu
	hesloTvar = regexp.MustCompile(`^[A-Za-z0-9]{20,64}$`)
	kodTvar   = regexp.MustCompile(`^([0-9]{6}|[A-Z0-9]{10})$`)
	parTvar   = regexp.MustCompile(`^[A-Z0-9]{20}$`)
	errCudzi  = errors.New("HelpDesk toto spojenie nepozná")
)

func novyTechnik(cesta string) *technik {
	t := &technik{cesta: cesta, http: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		ukaz: func() {}, pripoj: spustiAjkaDesk, uloz: ulozKluc, nacit: nacitajKluc, zmaz: zmazKluc}
	t.v = pohlad{Faza: "nove", Adresa: adresaHelpDesku}
	var s spojenie
	if b, err := os.ReadFile(cesta); err == nil && json.Unmarshal(b, &s) == nil {
		if s.kluc, err = t.nacit(); err == nil && len(s.kluc) == 32 {
			t.s, t.v.Faza, t.v.Adresa = &s, "caka", s.Adresa
		}
	}
	return t
}

func (t *technik) pohlad() pohlad {
	t.mu.Lock()
	defer t.mu.Unlock()
	v := t.v
	v.Ziadosti = []*ziadost{}
	for _, z := range t.v.Ziadosti {
		k := *z
		v.Ziadosti = append(v.Ziadosti, &k)
	}
	return v
}

func (t *technik) pracuje() bool {
	for _, z := range t.pohlad().Ziadosti {
		if z.potvrdil && z.Stav != "koniec" {
			return true
		}
	}
	return false
}

// ---------- spojenie s HelpDeskom

func (t *technik) volaj(s *spojenie, op string, telo []byte) ([]byte, error) {
	cas := strconv.FormatInt(time.Now().Unix(), 10)
	r, err := http.NewRequest("POST", s.Adresa+"/hd?op="+op, bytes.NewReader(telo))
	if err != nil {
		return nil, err
	}
	r.Header.Set("X-Fdc-Kto", s.ID)
	r.Header.Set("X-Fdc-Cas", cas)
	r.Header.Set("X-Fdc-Podpis", obalka.Podpis(obalka.Odvod(s.kluc, "web"), op+"|"+s.ID+"|"+cas+"|"+obalka.Sucet(telo)))
	w, err := t.http.Do(r)
	if err != nil {
		return nil, errors.New("HelpDesk neodpovedá, skontroluj internet")
	}
	defer w.Body.Close()
	b, err := io.ReadAll(io.LimitReader(w.Body, 4<<20))
	switch {
	case err != nil:
		return nil, errors.New("spojenie s HelpDeskom sa prerušilo")
	case w.StatusCode == 404:
		return nil, errCudzi
	case w.StatusCode == 403:
		return nil, errors.New("hodiny tohto počítača sú mimo, oprav dátum a čas")
	case w.StatusCode == 429:
		return nil, errors.New("HelpDesk je zaneprázdnený, skús to o chvíľu")
	case w.StatusCode != 200:
		return nil, fmt.Errorf("HelpDesk odpovedal %d", w.StatusCode)
	}
	return b, nil
}

func (t *technik) posli(s *spojenie, m map[string]any) error {
	if s == nil {
		return errors.New("počítač nie je spárovaný")
	}
	if m["uuid"] == nil && m["typ"] != "registracia" {
		m["uuid"] = nahodne(16)
	}
	js, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = t.volaj(s, "vloz", obalka.Zabal(s.kluc, obalka.Hore, s.ID, js, nil))
	return err
}

func (t *technik) sparuj(adresa, kod string) error {
	t.odosli.Lock()
	defer t.odosli.Unlock()
	kod = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(kod))
	if !parTvar.MatchString(kod) {
		return errors.New("kód má 20 znakov, skopíruj ho celý")
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(adresa), "/"))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.User != nil {
		return errors.New("adresa HelpDesku nie je správna")
	}
	if p := t.pohlad(); p.Faza != "nove" {
		return errors.New("počítač už je spárovaný")
	}
	i, k := sha256.Sum256([]byte("FDC-HD-ID|"+kod)), sha256.Sum256([]byte("FDC-HD-KEY|"+kod))
	docasne := &spojenie{Adresa: u.String(), ID: hex.EncodeToString(i[:])[:32], kluc: k[:]}
	kl, _ := hex.DecodeString(nahodne(32))
	s := &spojenie{Adresa: u.String(), ID: nahodne(16), kluc: kl}
	// Najprv bezpečne uložiť, až potom použiť jednorazový kód.
	if err := t.uloz(kl); err != nil {
		return errors.New("kľúč sa nepodarilo bezpečne uložiť")
	}
	b, _ := json.Marshal(s)
	if err := os.WriteFile(t.cesta, b, 0o600); err != nil {
		return err
	}
	h, _ := os.Hostname()
	if err := t.posli(docasne, map[string]any{"typ": "registracia", "id": s.ID, "kluc": hex.EncodeToString(kl), "hostname": h, "verzia": "technik-" + verzia}); err != nil {
		os.Remove(t.cesta)
		t.zmaz()
		if errors.Is(err, errCudzi) {
			return errors.New("HelpDesk kód nepozná alebo už vypršal")
		}
		return err
	}
	t.mu.Lock()
	t.s, t.ahoj = s, false
	t.v = pohlad{Faza: "caka", Adresa: s.Adresa}
	t.mu.Unlock()
	return nil
}

func (t *technik) zabudni() error {
	if t.pracuje() {
		return errors.New("najprv skonči otvorený prístup")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.zmaz()
	os.Remove(t.cesta)
	t.s, t.ahoj, t.v = nil, false, pohlad{Faza: "nove", Adresa: t.v.Adresa}
	return nil
}

func (t *technik) slucka() {
	for {
		t.krok()
		time.Sleep(2500 * time.Millisecond)
	}
}

func (t *technik) krok() {
	t.mu.Lock()
	s, ahoj := t.s, t.ahoj
	t.uprac()
	t.mu.Unlock()
	if s == nil {
		return
	}
	err := t.prevezmi(s)
	if err == nil && !ahoj {
		if err = t.posli(s, map[string]any{"typ": "ahoj"}); err == nil {
			t.mu.Lock()
			t.ahoj = true
			t.mu.Unlock()
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.s != s {
		return
	}
	switch {
	case errors.Is(err, errCudzi):
		t.v.Faza, t.v.Spojenie = "caka", "" // do potvrdenia vo FDC – HelpDesk server zariadenie nepozná
	case err != nil:
		t.v.Spojenie = veta(err.Error())
	default:
		t.v.Spojenie = ""
	}
}

// uprac: skončené žiadosti ostanú chvíľu na pohľade.
func (t *technik) uprac() {
	var z []*ziadost
	for _, x := range t.v.Ziadosti {
		if d := time.Since(x.zmena); x.Stav == "koniec" && d > 2*time.Minute || x.Stav == "caka" && d > 3*time.Minute {
			continue
		}
		z = append(z, x)
	}
	t.v.Ziadosti = z
}

func (t *technik) prevezmi(s *spojenie) error {
	b, err := t.volaj(s, "zober", nil)
	if err != nil {
		return err
	}
	var o struct {
		Spravy []struct {
			ID   json.RawMessage `json:"id"`
			Data string          `json:"data"`
		} `json:"spravy"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return errors.New("odpoveď HelpDesku nie je platná")
	}
	if len(o.Spravy) == 0 {
		return nil
	}
	var mam []json.RawMessage
	var js [][]byte
	for _, x := range o.Spravy {
		d, err := base64.StdEncoding.DecodeString(x.Data)
		if err == nil {
			var j []byte
			if j, _, err = obalka.Rozbal(s.kluc, obalka.Dole, s.ID, d); err == nil {
				js = append(js, j)
			}
		}
		mam = append(mam, x.ID)
	}
	// Potvrdiť skôr než spracovať: správa s heslom sa po páde programu nesmie použiť druhýkrát.
	h, _ := json.Marshal(mam)
	if _, err := t.volaj(s, "hotovo", h); err != nil {
		return err
	}
	for _, j := range js {
		t.sprava(j)
	}
	return nil
}

func (t *technik) najdi(id string) *ziadost {
	for _, z := range t.v.Ziadosti {
		if z.ID == id {
			return z
		}
	}
	return nil
}

func (z *ziadost) nastav(stav, text string) { z.Stav, z.Text, z.zmena = stav, text, time.Now() }

func (t *technik) sprava(js []byte) {
	var m struct {
		Typ, Meno, Totp, URI, Stav, Text, Pre, UUID string
		Praca                                       json.RawMessage
		Firma, Pocitac, Hostname, Ajkadesk, Heslo   string
		KodTreba                                    *bool `json:"kod_treba"`
		Zalozne                                     []string
	}
	if json.Unmarshal(js, &m) != nil {
		return
	}
	otvorit, heslo, komu := false, "", ""
	t.mu.Lock()
	switch m.Typ {
	case "registrovany", "technik":
		t.v.Faza = "ok"
		if m.Meno != "" {
			t.v.Meno = m.Meno
		}
		if m.Typ == "registrovany" {
			t.ahoj = false
		}
		if m.Totp != "" {
			t.v.Totp = m.Totp
			if m.Totp == "ano" {
				t.v.QR, t.v.Tajomstvo = "", ""
			}
		}
	case "totp_nastav":
		u, err := url.Parse(m.URI)
		if err != nil || u.Scheme != "otpauth" {
			break
		}
		k, err := qr.Encode(m.URI, qr.M)
		if err != nil {
			break
		}
		k.Scale = 6
		t.v.QR, t.v.Tajomstvo, t.v.TotpText, t.v.Totp = "data:image/png;base64,"+base64.StdEncoding.EncodeToString(k.PNG()), u.Query().Get("secret"), "", "nie"
		otvorit = true
	case "totp_ok":
		t.v.QR, t.v.Tajomstvo, t.v.TotpText, t.v.Totp, t.v.Zalozne = "", "", "", "ano", m.Zalozne
	case "totp_stav":
		t.v.TotpText = m.Text
	case "pristup_ziadost":
		if m.UUID == "" || t.najdi(m.UUID) != nil || len(t.v.Ziadosti) >= 20 {
			break
		}
		z := &ziadost{ID: m.UUID, Praca: strings.Trim(string(m.Praca), `"`), Firma: m.Firma, Pocitac: m.Pocitac, Hostname: m.Hostname, KodTreba: m.KodTreba == nil || *m.KodTreba}
		z.nastav("caka", "")
		t.v.Ziadosti = append([]*ziadost{z}, t.v.Ziadosti...)
		otvorit = true
	case "pristup_stav":
		if z := t.najdi(m.Pre); z != nil && z.Stav != "koniec" {
			switch m.Stav {
			case "zly_kod":
				z.potvrdil = false
				z.nastav("zly_kod", m.Text)
			case "nastavujem", "pripojeny":
				z.nastav(m.Stav, m.Text)
			default:
				z.Text = m.Text
			}
		}
	case "pristup_ok":
		z := t.najdi(m.Pre)
		if z == nil || !z.potvrdil || z.Stav == "koniec" || z.Stav == "otvoreny" || z.Stav == "pripojeny" {
			break // heslo, o ktoré tu nikto nežiadal
		}
		if !idTvar.MatchString(m.Ajkadesk) || !hesloTvar.MatchString(m.Heslo) {
			z.nastav("koniec", "HelpDesk poslal neplatné údaje. Skús to znova.")
			break
		}
		z.nastav("otvoreny", "")
		komu, heslo = m.Ajkadesk, m.Heslo
	case "pristup_koniec":
		if z := t.najdi(m.Pre); z != nil {
			z.potvrdil = false
			z.nastav("koniec", m.Text)
		}
	case "chyba":
		if z := t.najdi(m.Pre); z != nil {
			z.Text = m.Text
		} else {
			t.v.TotpText = m.Text
		}
	}
	s := t.s
	t.mu.Unlock()
	if heslo != "" {
		if err := t.pripoj(komu, heslo); err != nil {
			t.posli(s, map[string]any{"typ": "pristup_hotovo", "pre": m.Pre})
			t.mu.Lock()
			if z := t.najdi(m.Pre); z != nil {
				z.potvrdil = false
				z.nastav("koniec", veta(err.Error()))
			}
			t.mu.Unlock()
		}
	}
	if otvorit {
		t.ukaz()
	}
}

// ---------- čo robí technik

func cistyKod(k string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(k))
}

func (t *technik) totp(kod string) error {
	kod = cistyKod(kod)
	if len(kod) != 6 || !kodTvar.MatchString(kod) {
		return errors.New("kód má 6 číslic")
	}
	t.mu.Lock()
	s := t.s
	t.v.TotpText = ""
	t.mu.Unlock()
	return t.posli(s, map[string]any{"typ": "totp_potvrd", "kod": kod})
}

func (t *technik) kodyMam() { t.mu.Lock(); t.v.Zalozne = nil; t.mu.Unlock() }

func (t *technik) potvrd(id, kod string) error {
	t.mu.Lock()
	z, s := t.najdi(id), t.s
	if z == nil || z.Stav != "caka" && z.Stav != "zly_kod" {
		t.mu.Unlock()
		return errors.New("táto žiadosť už neplatí")
	}
	kod = cistyKod(kod)
	if z.KodTreba && !kodTvar.MatchString(kod) {
		t.mu.Unlock()
		return errors.New("kód má 6 číslic, záložný 10 znakov")
	}
	pred := z.Stav
	z.potvrdil = true
	z.nastav("overujem", "")
	t.mu.Unlock()
	m := map[string]any{"typ": "pristup_potvrd", "pre": id}
	if z.KodTreba {
		m["kod"] = kod
	}
	err := t.posli(s, m)
	if err != nil {
		t.mu.Lock()
		z.potvrdil = false
		z.nastav(pred, "")
		t.mu.Unlock()
	}
	return err
}

func (t *technik) odmietni(id string) error { return t.ukonci(id, "pristup_odmietni", "Odmietnuté.") }
func (t *technik) skonci(id string) error {
	return t.ukonci(id, "pristup_hotovo", "Spojenie sa ukončuje.")
}

func (t *technik) ukonci(id, typ, text string) error {
	t.mu.Lock()
	z, s := t.najdi(id), t.s
	t.mu.Unlock()
	if z == nil {
		return errors.New("táto žiadosť už neplatí")
	}
	if err := t.posli(s, map[string]any{"typ": typ, "pre": id}); err != nil {
		return err
	}
	t.mu.Lock()
	z.potvrdil = false
	z.nastav("koniec", text)
	t.mu.Unlock()
	return nil
}
