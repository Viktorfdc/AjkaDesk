//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const sluzbaPristup = "FDC AjkaDesk pristup"

type miesto struct{ *pocitac }

// Nastavenia, ktoré prístup technikov mení. Kľúč je „sekcia|meno“, prvé dva sú v AjkaDesk.toml, ostatné v AjkaDesk2.toml.
var pristupHeslo = []string{"|password", "|salt"}
var pristupVolby = []string{"options|verification-method", "options|approve-mode", "options|api-server", "options|allow-hide-cm"}

func suborAjka2() string { return filepath.Join(nastavenia("AjkaDesk"), "AjkaDesk2.toml") }

func dvojica(k string) (string, string) {
	i := strings.Index(k, "|")
	return k[:i], k[i+1:]
}

// zmen upraví nastavenia pri zastavenom programe. Službu, ktorá predtým nebežala, nespúšťa.
func (m miesto) zmen(h map[string]string) error {
	stav, _, err := stavSluzby("AjkaDesk")
	bezala := err == nil && stav == svc.Running
	if err := m.Zastav("AjkaDesk"); err != nil {
		return err
	}
	for c, kl := range map[string][]string{suborAjka(): pristupHeslo, suborAjka2(): pristupVolby} {
		var b []byte
		if b, err = os.ReadFile(c); err != nil {
			break
		}
		t := string(b)
		for _, k := range kl {
			if v, ok := h[k]; ok {
				s, n := dvojica(k)
				t = zmenRiadok(t, s, n, v)
			}
		}
		if err = prepis(c, t); err != nil {
			break
		}
	}
	if bezala {
		if e := m.Spusti("AjkaDesk"); err == nil {
			err = e
		}
	}
	return err
}

// prepis cez dočasný súbor, aby po výpadku prúdu neostal polovičný.
func prepis(c, t string) error {
	n := c + ".fdc"
	if err := os.WriteFile(n, []byte(t), 0o600); err != nil {
		return err
	}
	if err := os.Rename(n, c); err != nil {
		os.Remove(n)
		return err
	}
	return nil
}

func (m miesto) Zapni(port int) (map[string]string, error) {
	if port == 0 {
		u := map[string]string{}
		for c, kl := range map[string][]string{suborAjka(): pristupHeslo, suborAjka2(): pristupVolby} {
			b, err := os.ReadFile(c)
			if err != nil {
				return nil, err
			}
			for _, k := range kl {
				s, n := dvojica(k)
				u[k] = surovy(string(b), s, n)
			}
		}
		return u, nil
	}
	return nil, m.zmen(map[string]string{
		"|password":                   "",
		"options|verification-method": "'use-permanent-password'",
		"options|approve-mode":        "'password'",
		"options|allow-hide-cm":       "'N'",
		"options|api-server":          "'http://127.0.0.1:" + strconv.Itoa(port) + "'",
	})
}

func (m miesto) Vypni(u map[string]string) error {
	if len(u) == 0 {
		return errors.New("pôvodné nastavenia nie sú uložené")
	}
	z := map[string]string{}
	for k, v := range u {
		// Trvalé heslo AjkaDesk nemá mať, vráti sa iba tam, kde niet inej cesty na počítač.
		if k != "|password" || !m.TeamViewer() {
			z[k] = v
		}
	}
	return m.zmen(z)
}

func (m miesto) Sedi(port int) bool {
	b, err := os.ReadFile(suborAjka2())
	if err != nil {
		return false
	}
	h := func(n string) string { return strings.ToLower(strings.Trim(surovy(string(b), "options", n), `"'`)) }
	return heslo() == "" && h("verification-method") == "use-permanent-password" && h("approve-mode") == "password" &&
		h("allow-hide-cm") != "y" && h("api-server") == "http://127.0.0.1:"+strconv.Itoa(port)
}

// heslo je zašifrovaný zápis trvalého hesla. Keď sa nedá prečítať, vráti „?“, teda ani prázdne, ani zmenené.
func heslo() string {
	b, err := os.ReadFile(suborAjka())
	if err != nil {
		return "?"
	}
	return strings.Trim(surovy(string(b), "", "password"), `"'`)
}

func (m miesto) prikazHeslo(h string) error {
	o, _, err := spusti(20*time.Second, exe("AjkaDesk"), "--password", h)
	if err != nil {
		return errors.New("AjkaDesk zmenu hesla nedokončil") // chyba nesmie niesť príkaz s heslom
	}
	if strings.TrimSpace(o) != "Done!" {
		return errors.New("AjkaDesk zmenu hesla neprijal")
	}
	return nil
}

func (m miesto) NastavHeslo(h string) error {
	pred := heslo()
	if err := m.prikazHeslo(h); err != nil {
		return err
	}
	for i := 0; i < 20; i++ {
		if x := heslo(); x != "?" && x != "" && x != pred {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("nové heslo sa v nastaveniach neprejavilo")
}

func (m miesto) ZrusHeslo() error {
	if heslo() == "" {
		return nil
	}
	if err := m.prikazHeslo(""); err != nil {
		return err
	}
	for i := 0; i < 20; i++ {
		if heslo() == "" {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("heslo v nastaveniach ostalo")
}

// VynutZrusenie: náhodné heslo, ktoré nikto nepozná, a keď ani to nejde, zastavenie programu a zmazanie priamo zo súboru.
func (m miesto) VynutZrusenie() error {
	if m.NastavHeslo(nahodne(24)) == nil {
		return nil
	}
	return m.zmen(map[string]string{"|password": ""})
}

func (m miesto) Restart() error {
	vypnuta := m.VypnutaClovekom("AjkaDesk")
	if err := m.Zastav("AjkaDesk"); err != nil || vypnuta {
		return err
	}
	return m.Spusti("AjkaDesk")
}

func (m miesto) Pripraveny() error {
	switch v, bezi := m.AjkaDesk(); {
	case v == "":
		return errors.New("AjkaDesk tu nie je nainštalovaný")
	case m.VypnutaClovekom("AjkaDesk"):
		return errors.New("službu AjkaDesk vypol používateľ")
	case !bezi:
		return errors.New("AjkaDesk nebeží")
	}
	return nil
}

func (m miesto) Zamkni() (func(), error) { return zamkni(cesta(m.dir, "zamok")) }
func (m miesto) Hodiny() time.Time       { return time.Now() }

// Spojenie hľadá okno pripojenia priamo vo Windowse. Keď sa to nedá zistiť, radšej odpovie, že beží.
func (m miesto) Spojenie() bool {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		if !strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), "AjkaDesk.exe") {
			continue
		}
		t, err := prikazovyRiadok(e.ProcessID)
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			continue // medzitým skončil
		}
		if err != nil {
			return m.PrebiehaSpojenie() // staré Windowsy
		}
		if strings.Contains(t, " --cm") {
			return true
		}
	}
	return false
}

func prikazovyRiadok(pid uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	b := make([]uint64, 8192) // zarovnané, dlhší príkazový riadok Windows neumožňuje
	if err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&b[0]), uint32(len(b)*8), nil); err != nil {
		return "", err
	}
	return (*windows.NTUnicodeString)(unsafe.Pointer(&b[0])).String(), nil
}

// ---------- služba

// zabezpecSluzbu vytvorí a spustí službu prístupu. Bez pokynu z HelpDesku iba čaká a nič nemení.
func zabezpecSluzbu(dir string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(sluzbaPristup)
	if nieJeSluzba(err) {
		s, err = m.CreateService(sluzbaPristup, cesta(dir, "AjkaDesk-strazca.exe"), mgr.Config{StartType: mgr.StartAutomatic,
			DisplayName: sluzbaPristup, Description: "FDC: jednorazový prístup technikov cez HelpDesk"}, "--sluzba")
	}
	if err != nil {
		return err
	}
	defer s.Close()
	znova := func(t time.Duration) mgr.RecoveryAction {
		return mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: t}
	}
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{znova(5 * time.Second), znova(30 * time.Second), znova(2 * time.Minute)}, 86400); err != nil {
		return err
	}
	q, err := s.Query()
	if err != nil || q.State != svc.Stopped {
		return err
	}
	return s.Start()
}

func zrusSluzbu() error {
	err := sluzba(sluzbaPristup, func(s *mgr.Service) error {
		s.Control(svc.Stop)
		for i := 0; i < 60; i++ {
			if q, err := s.Query(); err != nil || q.State == svc.Stopped {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		return s.Delete()
	})
	if nieJeSluzba(err) {
		return nil
	}
	return err
}

type obsluha struct{ dir string }

func (o obsluha) Execute(_ []string, r <-chan svc.ChangeRequest, s chan<- svc.Status) (bool, uint32) {
	s <- svc.Status{State: svc.StartPending}
	stop, koniec := make(chan struct{}), make(chan error, 1)
	go func() { koniec <- behPristupu(o.dir, stop) }()
	bezi := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	s <- bezi
	for {
		select {
		case err := <-koniec:
			if err != nil {
				zapis(o.dir, "prístup: "+err.Error())
			}
			os.Exit(1) // Windows službu spustí znova, aj po výmene strážcu novým
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				s <- bezi
			case svc.Stop, svc.Shutdown:
				s <- svc.Status{State: svc.StopPending, WaitHint: 60_000}
				close(stop)
				<-koniec
				return false, 0
			}
		}
	}
}

func sluzbaBeh(dir string) error { return svc.Run(sluzbaPristup, obsluha{dir}) }

func behPristupu(dir string, stop <-chan struct{}) error {
	var n Nastavenie
	if err := nacitajJSON(cesta(dir, "nastavenie.json"), &n); err != nil {
		return err
	}
	if err := n.over(); err != nil {
		return err
	}
	st := &StavPristupu{}
	if err := nacitajJSON(cesta(dir, "pristup.json"), st); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("pristup.json: %w", err)
	}
	uloz := func() error { return ulozJSON(cesta(dir, "pristup.json"), st) }
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(st.Port))
	if err != nil && st.Port != 0 {
		l, err = net.Listen("tcp", "127.0.0.1:0") // port medzitým obsadil iný program
	}
	if err != nil {
		return err
	}
	defer l.Close()
	if p := l.Addr().(*net.TCPAddr).Port; p != st.Port {
		st.Port = p
		if err := uloz(); err != nil {
			return err
		}
	}
	p := novyPristup(miesto{&pocitac{n, dir}}, st, uloz, func(t string) { zapis(dir, t) })
	p.over = func(m, pod string) (*Povolenie, error) {
		a := &Stav{} // zrušené kľúče pozná aktualizácia
		if err := nacitajJSON(cesta(dir, "stav.json"), a); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return overPovolenie(m, pod, n.ID, doverovane(), a.ZruseneKluce)
	}
	h := &http.Server{Handler: p, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10}
	go h.Serve(l)
	defer h.Close()

	// Keď sa vymení strážca alebo jeho nastavenie, služba skončí a Windows ju spustí s novým. Nikdy nie uprostred prístupu.
	x, err := os.Executable()
	if err != nil {
		return err
	}
	pred, err := os.Stat(x)
	if err != nil {
		return err
	}
	var kontrola time.Time
	p.nahradeny = func() bool {
		if time.Since(kontrola) < time.Minute {
			return false
		}
		kontrola = time.Now()
		if i, err := os.Stat(cesta(dir, "AjkaDesk-strazca.exe")); err == nil && !os.SameFile(i, pred) {
			return true
		}
		var x Nastavenie // DesktopInfo po výmene kľúča zapíše nový
		return nacitajJSON(cesta(dir, "nastavenie.json"), &x) == nil && x.over() == nil && x != n
	}
	p.slucka(novyKanal(n), stop)
	return nil
}

func stavPristupu(dir string) string {
	var st StavPristupu
	nacitajJSON(cesta(dir, "pristup.json"), &st)
	st.Ulozene = nil // zašifrované heslo sa nevypisuje
	b, _ := json.Marshal(st)
	return string(b)
}

func vratPristup(dir string) error {
	if err := zrusSluzbu(); err != nil {
		return err
	}
	st := &StavPristupu{}
	if err := nacitajJSON(cesta(dir, "pristup.json"), st); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if st.Povoleny || st.Zapina {
		if err := (miesto{&pocitac{dir: dir}}).Vypni(st.Ulozene); err != nil {
			return err
		}
	}
	return os.Remove(cesta(dir, "pristup.json"))
}

// ---------- náhradná cesta na počítač

func (p *pocitac) TeamViewer() bool {
	for _, n := range []string{"TeamViewer", "TeamViewer9", "TeamViewer8"} {
		if s, _, err := stavSluzby(n); err == nil && s == svc.Running {
			return true
		}
	}
	return false
}

// ---------- otázka na obrazovke

var wtsSendMessage = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSSendMessageW")

const suhlasDo = 45 // sekúnd

// Spytaj ukáže otázku prihlásenému človeku, ktorý je práve pri obrazovke. Predvolené je Nie, bez odpovede sa nič nepovolí.
func (m miesto) Spytaj(kto string) error {
	var s *windows.WTS_SESSION_INFO
	var n uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &s, &n); err != nil {
		return errors.New("na obrazovku sa nedá opýtať")
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(s)))
	for _, x := range unsafe.Slice(s, n) {
		var t windows.Token
		if x.State != windows.WTSActive || windows.WTSQueryUserToken(x.SessionID, &t) != nil {
			continue
		}
		t.Close()
		nazov := windows.StringToUTF16("AjkaDesk: vzdialené pripojenie")
		text := windows.StringToUTF16(kto + " sa chce pripojiť na tento počítač a vidieť jeho obrazovku.\n\nPovoliť?")
		var odp uint32
		const anoNie, otaznik, druheTlacidlo, navrchu = 0x4, 0x20, 0x100, 0x40000 | 0x10000
		r, _, _ := wtsSendMessage.Call(0, uintptr(x.SessionID), uintptr(unsafe.Pointer(&nazov[0])), uintptr(2*(len(nazov)-1)), uintptr(unsafe.Pointer(&text[0])), uintptr(2*(len(text)-1)),
			anoNie|otaznik|druheTlacidlo|navrchu, suhlasDo, uintptr(unsafe.Pointer(&odp)), 1)
		switch {
		case r == 0:
			return errors.New("na obrazovku sa nedá opýtať")
		case odp == 6:
			return nil
		case odp == 7:
			return errors.New("človek pri počítači pripojenie odmietol")
		}
		return errors.New("pri počítači nikto neodpovedal")
	}
	return errors.New("pri počítači nie je nikto prihlásený, pripojenie nemá kto povoliť")
}
