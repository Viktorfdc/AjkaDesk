package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mrand "math/rand"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"ajkadesk/strazca/obalka"
)

// Prístup technikov: HelpDesk pošle jednorazové heslo, strážca ho nastaví najviac na dve minúty a po pripojení zruší.
// Rozhranie: ROZHRANIE-PRISTUP.md. Heslo sa nikdy nezapisuje na disk ani do záznamu.

const (
	platiMax    = 120 * time.Second
	ticho       = 60 * time.Second // AjkaDesk hlási živé spojenia každé 3 sekundy, bez nich aspoň každých 15
	cmKazdych   = 30 * time.Second
	sediKazdych = 10 * time.Minute
)

// Miesto je všetko, čo prístup robí s počítačom. Skúšky ho nahrádzajú vymysleným.
type Miesto interface {
	NastavHeslo(h string) error // vráti chybu, keď sa zmena neprejavila v nastaveniach
	ZrusHeslo() error
	VynutZrusenie() error // pri zastavenej službe, keď ZrusHeslo neprejde
	Restart() error       // ukončí všetky spojenia
	Zapni(port int) (map[string]string, error)
	Vypni(ulozene map[string]string) error
	Spytaj(text string) error // nil iba po ťuknutí na Áno človekom pri počítači
	Pripraveny() error        // AjkaDesk beží a nevypol ho človek
	Spojenie() bool           // beží okno pripojenia, aj keď druhá strana ešte neprešla heslom
	Sedi(port int) bool       // nastavenia sú také, aké ich Zapni nechal
	Zamkni() (func(), error)
	Hodiny() time.Time // čas s plynúcou zložkou, posun hodín Windowsu ju nemení
}

type StavPristupu struct {
	Povoleny bool              `json:"povoleny"`
	Ulozene  map[string]string `json:"ulozene,omitempty"` // pôvodné riadky nastavení, aj zašifrované trvalé heslo
	Port     int               `json:"port,omitempty"`
	Pristup  string            `json:"pristup,omitempty"`
	Stav     string            `json:"stav,omitempty"`
	Heslo    bool              `json:"heslo,omitempty"` // jednorazové heslo môže byť nastavené
	Zapina   bool              `json:"zapina,omitempty"`
	// Posledné povolenie z Macu. Zmazaním súboru sa prístup iba vypne, číslo zároveň bráni návratu k staršiemu.
	Povolenie *Povolenie `json:"povolenie,omitempty"`
}

type Udalost struct {
	ID       string `json:"id"`
	Druh     string `json:"druh"`
	Cas      int64  `json:"cas"`
	Pristup  string `json:"pristup,omitempty"`
	PeerID   string `json:"peer_id"`
	PeerMeno string `json:"peer_meno"`
	Nazov    string `json:"nazov"`
	Velkost  int64  `json:"velkost"`
}

type OtazkaPristupu struct {
	Nonce    string    `json:"nonce"`
	Povoleny bool      `json:"povoleny"`
	Cislo    int64     `json:"cislo"` // ktoré povolenie z Macu tu platí, 0 = žiadne
	Heslo    string    `json:"heslo"` // ziadne, jednorazove, trvale
	Pristup  string    `json:"pristup"`
	Stav     string    `json:"stav"`
	Text     string    `json:"text"`
	Udalosti []Udalost `json:"udalosti"`
}

type OdpovedPristupu struct {
	Povolenie *struct {
		M string `json:"m"`
		P string `json:"p"`
	} `json:"povolenie"`
	Povol  *bool `json:"povol"`
	Nastav *struct {
		Pristup string `json:"pristup"`
		Heslo   string `json:"heslo"`
		PlatiS  int    `json:"plati_s"`
		Suhlas  string `json:"suhlas"` // neprázdne: opýtať sa človeka pri počítači, text je v otázke
	} `json:"nastav"`
	Zrus       []string `json:"zrus"`
	Odpoj      bool     `json:"odpoj"`
	UdalostiOK []string `json:"udalosti_ok"`
	DalsiO     int      `json:"dalsi_o"`
}

type Pristup struct {
	m     Miesto
	st    *StavPristupu
	uloz  func() error
	zapis func(string)

	mu       sync.Mutex       // chráni spojenia a udalosti, plní ich miestny server
	spojenia map[string]*zive // iba tie, ktoré prešli heslom
	tlkot    time.Time        // posledné hlásenie živých spojení
	bolo     bool             // od nastavenia hesla sa niekto pripojil
	udalosti []Udalost
	zmena    bool // prišlo hlásenie, treba sa pozrieť hneď

	text      string
	od        time.Time
	plati     time.Duration
	odomkni   func()
	cmKedy    time.Time
	slepo     bool // strážca sa počas spojenia reštartoval, vidí už iba okno pripojenia
	sediKedy  time.Time
	nahradeny func() bool
	neznamy   []string // ID, ktoré HelpDesk ruší a tu nie sú
	over      func(m, p string) (*Povolenie, error)
	teraz     func() time.Time // hodiny na platnosť povolenia
}

type zive struct {
	Udalost
	chyba int
}

var (
	pristupTvar = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	hesloTvar   = regexp.MustCompile(`^[A-Za-z0-9]{20,64}$`)
)

func nahodne(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (p *Pristup) stav(s, t string) {
	p.st.Stav, p.text = s, t
	if err := p.uloz(); err != nil {
		p.zapis("pristup.json: " + err.Error())
	}
	if s != "" {
		p.zapis("prístup " + p.st.Pristup + ": " + s + " " + t)
	}
}

// aktivny: heslo platí alebo je niekto pripojený. Vtedy nesmie bežať aktualizácia.
func (p *Pristup) aktivny() bool { return p.st.Heslo || p.st.Stav == "pripojene" }

func (p *Pristup) uvolni() {
	if p.odomkni != nil && !p.aktivny() {
		p.odomkni()
		p.odomkni = nil
	}
}

func (p *Pristup) zamkni() bool {
	if p.odomkni == nil {
		o, err := p.m.Zamkni()
		if err != nil {
			return false
		}
		p.odomkni = o
	}
	return true
}

// Start sa volá pred prvým ozvaním: heslo, ktoré ostalo po páde alebo vypnutí, sa najprv zruší.
func (p *Pristup) Start() {
	if p.st.Zapina {
		// Zapínanie sa prerušilo. Uložené sú pôvodné hodnoty, vrátiť ich je vždy bezpečné.
		if p.zamkni() {
			if err := p.m.Vypni(p.st.Ulozene); err != nil {
				p.zapis("návrat nastavení: " + err.Error())
			} else {
				p.st.Zapina, p.st.Ulozene = false, nil
				p.uloz()
			}
		}
	}
	if p.st.Heslo || p.st.Stav == "pripojene" {
		bolo := p.st.Stav
		if err := p.zrusHeslo(); err != nil {
			p.stav("chyba", "zvyšné heslo sa nepodarilo zrušiť: "+err.Error())
		} else if bolo == "pripojene" && p.m.Spojenie() {
			p.zamkni()
			p.slepo = true
		} else if bolo == "pripojene" {
			p.stav("zrusene", "počítač alebo strážca sa reštartoval")
		} else {
			p.stav("vyprsane", "počítač alebo strážca sa reštartoval")
		}
	}
	p.uvolni()
}

func (p *Pristup) zrusHeslo() error {
	if !p.st.Heslo {
		return nil
	}
	var err error
	for i := 0; i < 3; i++ {
		if err = p.m.ZrusHeslo(); err == nil {
			break
		}
	}
	if err != nil {
		p.zapis("zrušenie hesla: " + err.Error())
		if e := p.m.VynutZrusenie(); e != nil {
			return e // Heslo ostáva zapísané ako možné, ďalší krok to skúsi znova.
		}
	}
	p.st.Heslo = false
	return p.uloz()
}

// Krok sa volá každú sekundu. Rozhoduje podľa plynúceho času, posun hodín Windowsu môže platnosť iba skrátiť.
func (p *Pristup) Krok() (treba bool) {
	t := p.m.Hodiny()
	p.mu.Lock()
	if len(p.spojenia) > 0 && t.Sub(p.tlkot) > ticho {
		p.skonci(func(string) bool { return true }) // AjkaDesk mlčí, teda nebeží
	}
	n, bolo, zmena := len(p.spojenia), p.bolo, p.zmena
	p.zmena = false
	p.mu.Unlock()
	if !p.aktivny() {
		p.dohliadni(t)
		return zmena
	}
	defer p.uvolni()
	if p.st.Heslo {
		stene := t.Round(0).Sub(p.od.Round(0))
		vyprsalo := p.od.IsZero() || t.Sub(p.od) >= p.plati || stene >= p.plati || stene < -5*time.Second
		if !bolo && !vyprsalo {
			return zmena
		}
		if err := p.zrusHeslo(); err != nil {
			if p.st.Stav != "chyba" {
				p.stav("chyba", "heslo sa nepodarilo zrušiť: "+err.Error())
				return true
			}
			return zmena
		}
		if bolo {
			p.stav("pripojene", "")
			return true
		}
		// Okno pripojenia bez záznamu o prihlásení: nevieme, kto to je, preto spojenie nesmie ostať.
		if p.m.Spojenie() {
			if err := p.m.Restart(); err != nil {
				p.stav("chyba", "neznáme spojenie sa nepodarilo ukončiť: "+err.Error())
				return true
			}
		}
		if p.st.Stav != "chyba" {
			p.stav("vyprsane", "")
		}
		return true
	}
	if n > 0 {
		return zmena
	}
	if p.slepo {
		if t.Sub(p.cmKedy) < cmKazdych {
			return zmena
		}
		p.cmKedy = t
		if p.m.Spojenie() {
			return zmena
		}
	}
	p.slepo = false
	p.stav("zrusene", "spojenie skončilo")
	return true
}

// dohliadni: návrat na staršiu verziu obnoví zálohu nastavení a s ňou aj trvalé heslo. Rozhoduje posledný pokyn HelpDesku.
func (p *Pristup) dohliadni(t time.Time) {
	if !p.st.Povoleny || !p.sediKedy.IsZero() && t.Sub(p.sediKedy) < sediKazdych {
		return
	}
	p.sediKedy = t
	if !p.smie() { // povolenie vypršalo alebo je v ňom zákaz
		defer p.uvolni()
		if p.prepni(false) {
			p.zapis("povolenie z Macu už neplatí, prístup technikov je vypnutý")
		}
		return
	}
	p.zosulad()
}

func (p *Pristup) zosulad() error {
	if p.m.Sedi(p.st.Port) {
		return nil
	}
	if !p.zamkni() {
		return errors.New("práve prebieha aktualizácia")
	}
	defer p.uvolni()
	if p.m.Spojenie() {
		return errors.New("na počítači je niekto pripojený")
	}
	_, err := p.m.Zapni(p.st.Port)
	if err == nil && !p.m.Sedi(p.st.Port) {
		err = errors.New("nastavenia AjkaDesku sa nedržia")
	}
	if err != nil {
		p.zapis("nastavenia prístupu: " + err.Error())
	} else {
		p.zapis("nastavenia prístupu sa zmenili, sú opravené")
	}
	return err
}

// skonci zapíše koniec spojení, ktoré vyberie f. Volá sa so zámkom.
func (p *Pristup) skonci(f func(string) bool) {
	for k, u := range p.spojenia {
		if f(k) {
			delete(p.spojenia, k)
			p.pridaj(Udalost{Druh: "koniec", PeerID: u.PeerID, PeerMeno: u.PeerMeno})
			p.zmena = true
		}
	}
}

func (p *Pristup) otazka() OtazkaPristupu {
	o := OtazkaPristupu{Nonce: nahodne(16), Povoleny: p.st.Povoleny, Heslo: "ziadne", Pristup: p.st.Pristup, Stav: p.st.Stav, Text: skrat(p.text, 300), Udalosti: []Udalost{}}
	if p.st.Povolenie != nil {
		o.Cislo = p.st.Povolenie.Cislo
	}
	if !p.st.Povoleny {
		o.Heslo = "trvale"
	} else if p.st.Heslo {
		o.Heslo = "jednorazove"
	}
	if len(p.neznamy) > 0 {
		o.Pristup, o.Stav, o.Text = p.neznamy[0], "zrusene", "taký prístup tu nie je"
		p.neznamy = p.neznamy[1:]
	}
	p.mu.Lock()
	n := len(p.udalosti)
	if n > 50 {
		n = 50
	}
	o.Udalosti = append(o.Udalosti, p.udalosti[:n]...)
	p.mu.Unlock()
	return o
}

// Vykonaj spracuje overenú odpoveď. Vráti true, keď sa má strážca hneď ozvať s výsledkom.
func (p *Pristup) Vykonaj(o OdpovedPristupu) (hned bool) {
	defer p.uvolni()
	p.mu.Lock()
	if len(o.UdalostiOK) > 0 {
		ok := map[string]bool{}
		for _, x := range o.UdalostiOK {
			ok[x] = true
		}
		var z []Udalost
		for _, u := range p.udalosti {
			if !ok[u.ID] {
				z = append(z, u)
			}
		}
		p.udalosti = z
	}
	p.mu.Unlock()

	zrus := o.Odpoj
	for _, id := range o.Zrus {
		if id == p.st.Pristup && p.st.Pristup != "" {
			zrus = true
		} else if pristupTvar.MatchString(id) && len(p.neznamy) < 20 {
			p.neznamy, hned = append(p.neznamy, id), true
		}
	}
	if zrus {
		p.ukonci()
		hned = true
	}
	if v := o.Povolenie; v != nil {
		if p.prijmi(v.M, v.P) {
			hned, p.sediKedy = true, time.Time{}
			if !p.smie() {
				p.ukonci() // zákaz z Macu platí aj na bežiace spojenie
			}
		}
	}
	if o.Povol != nil && *o.Povol != p.st.Povoleny && !p.aktivny() {
		if *o.Povol && !p.smie() {
			p.text = "chýba platné povolenie podpísané na Macu"
		} else {
			hned = p.prepni(*o.Povol) || hned
		}
	}
	if n := o.Nastav; n != nil && !zrus && n.Pristup != p.st.Pristup && pristupTvar.MatchString(n.Pristup) {
		p.nastav(n.Pristup, n.Heslo, n.Suhlas, time.Duration(n.PlatiS)*time.Second)
		hned = true
	}
	return hned
}

func (p *Pristup) smie() bool { return p.st.Povolenie.plati(p.teraz()) }

// prijmi uloží novšie povolenie z Macu. Staršie sa ticho odmietne, aby ním HelpDesk nezrušil novší zákaz.
func (p *Pristup) prijmi(m, pod string) bool {
	v, err := p.over(m, pod)
	if err != nil {
		p.text = "povolenie prístupu: " + err.Error()
		return false
	}
	if p.st.Povolenie != nil && v.Cislo <= p.st.Povolenie.Cislo {
		return false
	}
	stare := p.st.Povolenie
	p.st.Povolenie = v
	if err := p.uloz(); err != nil {
		p.st.Povolenie, p.text = stare, "povolenie sa nedá zapísať: "+err.Error()
		return false
	}
	p.text = ""
	p.zapis(fmt.Sprintf("nové povolenie prístupu z Macu, režim %d, platí do %s", v.Rezim, time.Unix(v.Do, 0).Format("2006-01-02")))
	return true
}

func (p *Pristup) ukonci() {
	if !p.aktivny() {
		if p.st.Pristup != "" && p.st.Stav != "zrusene" && p.st.Stav != "vyprsane" && p.st.Stav != "chyba" {
			p.stav("zrusene", "")
		}
		return
	}
	if err := p.zrusHeslo(); err != nil {
		p.stav("chyba", "heslo sa nepodarilo zrušiť: "+err.Error())
		return
	}
	// Zrušenie hesla bežiace spojenie neukončí, reštart služby áno. Reštartuje sa vždy, technik sa mohol pripojiť práve teraz.
	if err := p.m.Restart(); err != nil {
		p.stav("chyba", "spojenie sa nepodarilo ukončiť: "+err.Error())
		return
	}
	p.mu.Lock()
	p.skonci(func(string) bool { return true })
	p.mu.Unlock()
	p.slepo = false
	p.stav("zrusene", "")
}

func (p *Pristup) prepni(zapni bool) bool {
	if !p.zamkni() || p.m.Spojenie() {
		return false // skúsi sa pri ďalšom ozvaní
	}
	if !zapni {
		if err := p.m.Vypni(p.st.Ulozene); err != nil {
			p.text = "vypnutie prístupu: " + err.Error()
			p.zapis(p.text)
			return false
		}
		*p.st = StavPristupu{Port: p.st.Port, Povolenie: p.st.Povolenie}
		p.text = ""
		p.uloz()
		p.zapis("prístup technikov vypnutý, pôvodné nastavenia sú späť")
		return true
	}
	if err := p.m.Pripraveny(); err != nil {
		p.text = err.Error()
		return false
	}
	u, err := p.m.Zapni(0) // najprv iba prečíta pôvodné hodnoty
	if err == nil {
		p.st.Ulozene, p.st.Zapina = u, true
		if err = p.uloz(); err == nil {
			_, err = p.m.Zapni(p.st.Port)
		}
	}
	if err != nil {
		p.text = "zapnutie prístupu: " + err.Error()
		p.zapis(p.text)
		if p.st.Zapina && p.m.Vypni(p.st.Ulozene) == nil {
			p.st.Zapina, p.st.Ulozene = false, nil
			p.uloz()
		}
		return false
	}
	p.st.Povoleny, p.st.Zapina, p.text = true, false, ""
	p.uloz()
	p.zapis("prístup technikov zapnutý, trvalé heslo neplatí")
	return true
}

func (p *Pristup) nastav(id, heslo, suhlas string, plati time.Duration) {
	if p.aktivny() {
		p.neznamy = append(p.neznamy, id) // HelpDesk drží na počítači jeden prístup, druhý sa neprijme
		return
	}
	zle := func(t string) {
		p.st.Pristup = id
		p.stav("chyba", t)
	}
	switch {
	case !p.st.Povoleny:
		zle("prístup technikov tu nie je zapnutý")
		return
	case !p.smie():
		zle("chýba platné povolenie podpísané na Macu")
		return
	case !hesloTvar.MatchString(heslo) || plati <= 0:
		zle("zlé zadanie prístupu")
		return
	case !p.zamkni():
		zle("práve prebieha aktualizácia, skús to o chvíľu")
		return
	}
	if err := p.m.Pripraveny(); err != nil {
		zle(err.Error())
		return
	}
	if p.m.Spojenie() {
		zle("na počítači je už niekto pripojený")
		return
	}
	if err := p.zosulad(); err != nil {
		zle(err.Error())
		return
	}
	if !p.zamkni() {
		zle("práve prebieha aktualizácia, skús to o chvíľu")
		return
	}
	if suhlas == "" && p.st.Povolenie.Rezim == rezimSOtazkou {
		suhlas = "Technik FDC" // otázku určuje podpísané povolenie, HelpDesk ju vynechať nevie
	}
	if suhlas != "" {
		if err := p.m.Spytaj(skrat(suhlas, 200)); err != nil {
			zle(err.Error())
			return
		}
	}
	if plati > platiMax {
		plati = platiMax
	}
	// Na disku je najprv poznámka, až potom sa heslo nastaví. Po výpadku ho Start zruší.
	p.st.Pristup, p.st.Heslo, p.st.Stav, p.text = id, true, "", ""
	if err := p.uloz(); err != nil {
		p.st.Heslo = false
		zle("nedá sa zapísať stav: " + err.Error())
		return
	}
	p.od, p.plati, p.cmKedy = p.m.Hodiny(), plati, time.Time{}
	p.mu.Lock()
	p.bolo, p.spojenia = false, map[string]*zive{}
	p.mu.Unlock()
	if err := p.m.NastavHeslo(heslo); err != nil {
		if e := p.zrusHeslo(); e != nil {
			err = fmt.Errorf("%v, ani zrušiť: %v", err, e)
		}
		p.stav("chyba", "heslo sa nepodarilo nastaviť: "+err.Error())
		return
	}
	p.stav("nastavene", "")
}

// ---------- hlásenia AjkaDesku na 127.0.0.1

func (p *Pristup) pridaj(u Udalost) {
	if len(p.udalosti) >= 500 {
		return
	}
	u.ID, u.Cas, u.Pristup = nahodne(8), time.Now().Unix(), p.st.Pristup
	u.PeerID, u.PeerMeno, u.Nazov = skrat(u.PeerID, 64), skrat(u.PeerMeno, 100), skrat(u.Nazov, 200)
	p.udalosti = append(p.udalosti, u)
}

// ServeHTTP prijíma záznam spojení. Poslať ho môže hociktorý program na počítači, preto smie heslo iba skôr zrušiť.
func (p *Pristup) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Host, "127.0.0.1:") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
	if err != nil {
		return
	}
	// Prázdna odpoveď znamená pre AjkaDesk „nič nové“. Server vie cez ňu meniť nastavenia, to sa tu nikdy nedeje.
	switch r.URL.Path {
	case "/api/audit/conn":
		p.spojenie(b)
	case "/api/audit/file":
		p.subory(b)
	case "/api/heartbeat":
		p.zije(b)
	}
}

func (p *Pristup) spojenie(b []byte) {
	var z struct {
		Action string          `json:"action"`
		ConnID json.Number     `json:"conn_id"`
		Peer   json.RawMessage `json:"peer"`
	}
	if json.Unmarshal(b, &z) != nil || z.ConnID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	k := string(z.ConnID)
	if z.Action == "close" {
		p.skonci(func(x string) bool { return x == k })
		return
	}
	// Záznam „new“ príde ešte pred overením hesla, pripojenie znamená až ten s údajmi o druhej strane.
	var peer []string
	if json.Unmarshal(z.Peer, &peer) != nil || len(peer) == 0 || len(p.spojenia) >= 20 {
		return
	}
	if _, ok := p.spojenia[k]; ok {
		return
	}
	u := Udalost{Druh: "zaciatok", PeerID: peer[0]}
	if len(peer) > 1 {
		u.PeerMeno = peer[1]
	}
	p.spojenia[k], p.bolo, p.tlkot = &zive{Udalost: u}, true, p.m.Hodiny()
	p.pridaj(u)
	p.zmena = true
}

// zije: AjkaDesk posiela čísla všetkých živých spojení. Dve hlásenia bez spojenia znamenajú, že skončilo, aj keď sa záznam stratil.
func (p *Pristup) zije(b []byte) {
	var z struct {
		Conns []json.Number `json:"conns"`
	}
	if json.Unmarshal(b, &z) != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tlkot = p.m.Hodiny()
	m := map[string]bool{}
	for _, c := range z.Conns {
		m[string(c)] = true
	}
	p.skonci(func(k string) bool {
		u := p.spojenia[k]
		u.chyba++
		if m[k] {
			u.chyba = 0
		}
		return u.chyba >= 2
	})
}

func (p *Pristup) subory(b []byte) {
	var z struct {
		PeerID string `json:"peer_id"`
		Path   string `json:"path"`
		Info   string `json:"info"`
	}
	var i struct {
		Name  string               `json:"name"`
		Files [][2]json.RawMessage `json:"files"`
	}
	if json.Unmarshal(b, &z) != nil || json.Unmarshal([]byte(z.Info), &i) != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for n, f := range i.Files {
		if n >= 10 {
			break
		}
		u := Udalost{Druh: "subor", PeerID: z.PeerID, PeerMeno: i.Name}
		json.Unmarshal(f[0], &u.Nazov)
		json.Unmarshal(f[1], &u.Velkost)
		if u.Nazov == "" {
			u.Nazov = z.Path
		}
		u.Nazov = u.Nazov[strings.LastIndexAny(u.Nazov, `/\`)+1:] // iba názov, bez cesty
		p.pridaj(u)
	}
}

// ---------- spojenie s HelpDeskom

type kanal struct {
	n      Nastavenie
	k      []byte
	naposl int64
	posun  int64 // o koľko sú hodiny Windowsu mimo podľa HelpDesku
	c      *http.Client
}

var (
	errVypnute = errors.New("HelpDesk prístup nepozná")
	errCas     = errors.New("hodiny počítača sú mimo")
)

func novyKanal(n Nastavenie) *kanal {
	k, _ := hex.DecodeString(n.Kluc)
	return &kanal{n: n, k: obalka.Odvod(k, "pristup-v1"), c: &http.Client{Timeout: 20 * time.Second}}
}

func (s *kanal) Opytaj(o OtazkaPristupu) (OdpovedPristupu, error) {
	var v OdpovedPristupu
	js, err := json.Marshal(o)
	if err != nil {
		return v, err
	}
	for len(js) > 15000 && len(o.Udalosti) > 0 {
		o.Udalosti = o.Udalosti[:len(o.Udalosti)/2]
		js, _ = json.Marshal(o)
	}
	telo := obalka.Zabal(s.k, obalka.Hore, s.n.ID, js, nil)
	t := time.Now().Unix() + s.posun
	if t < s.naposl {
		t = s.naposl
	}
	s.naposl = t
	cas := strconv.FormatInt(t, 10)
	pod := obalka.Podpis(s.k, "pristup|"+s.n.ID+"|"+cas+"|"+obalka.Sucet(telo))
	r, err := http.NewRequest("POST", strings.TrimRight(s.n.HelpDesk, "/")+"/ad?op=pristup", bytes.NewReader(telo))
	if err != nil {
		return v, err
	}
	r.Header.Set("X-Fdc-Kto", s.n.ID)
	r.Header.Set("X-Fdc-Cas", cas)
	r.Header.Set("X-Fdc-Podpis", pod)
	w, err := s.c.Do(r)
	if err != nil {
		return v, err
	}
	defer w.Body.Close()
	b, err := io.ReadAll(io.LimitReader(w.Body, 20_001))
	if err != nil {
		return v, err
	}
	podpisane := obalka.Rovnake(w.Header.Get("X-Fdc-Podpis"), obalka.Podpis(s.k, "pristup-odpoved|"+pod+"|"+obalka.Sucet(b)))
	if w.StatusCode == 404 {
		return v, errVypnute
	}
	if w.StatusCode != 200 && w.StatusCode != 403 {
		return v, fmt.Errorf("HelpDesk odpovedal %d", w.StatusCode)
	}
	if !podpisane {
		if w.StatusCode == 403 {
			return v, errCas
		}
		return v, errors.New("odpoveď HelpDesku nemá platný podpis")
	}
	js, _, err = obalka.Rozbal(s.k, obalka.Dole, s.n.ID, b)
	if err != nil {
		return v, err
	}
	if w.StatusCode == 403 {
		// HelpDesk v podpísanej odpovedi povie svoj čas, hodiny Windowsu sa nemenia.
		var c struct {
			Cas int64 `json:"cas"`
		}
		if json.Unmarshal(js, &c) == nil && c.Cas > 0 {
			s.posun, s.naposl = c.Cas-time.Now().Unix(), 0
		}
		return v, errCas
	}
	return v, json.Unmarshal(js, &v)
}

// slucka beží v službe, kým sa nezatvorí stop.
func (p *Pristup) slucka(s interface {
	Opytaj(OtazkaPristupu) (OdpovedPristupu, error)
}, stop <-chan struct{}) {
	p.Start()
	kedy := time.Now()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		if p.Krok() {
			kedy = time.Now()
		}
		if p.nahradeny != nil && !p.aktivny() && p.nahradeny() {
			p.uvolni()
			return
		}
		if !time.Now().Before(kedy) {
			o, err := s.Opytaj(p.otazka())
			d := 10
			switch {
			case err == nil:
				d = o.DalsiO
				if d < 2 {
					d = 2
				} else if d > 600 {
					d = 600
				}
				if p.Vykonaj(o) {
					d = 0
				}
			case errors.Is(err, errVypnute):
				d = 300
			case errors.Is(err, errCas):
				d = 5
			case p.aktivny():
				d = 3
			case !p.st.Povoleny:
				d = 60
			}
			kedy = time.Now().Add(time.Duration(float64(d) * (0.9 + 0.2*mrand.Float64()) * float64(time.Second)))
		}
		select {
		case <-stop:
			if p.st.Heslo {
				if err := p.zrusHeslo(); err != nil {
					p.zapis("zrušenie hesla pri zastavení: " + err.Error())
				} else {
					p.stav("vyprsane", "strážca sa zastavil")
				}
			}
			p.uvolni()
			return
		case <-t.C:
		}
	}
}

func novyPristup(m Miesto, st *StavPristupu, uloz func() error, zapis func(string)) *Pristup {
	return &Pristup{m: m, st: st, uloz: uloz, zapis: zapis, spojenia: map[string]*zive{}, teraz: time.Now,
		over: func(string, string) (*Povolenie, error) { return nil, errors.New("povolenie sa nedá overiť") }}
}
