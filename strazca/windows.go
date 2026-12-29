//go:build windows

package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const uloha = "FDC AjkaDesk strazca"

type pocitac struct {
	n   Nastavenie
	dir string
}

func novyPocitac(n Nastavenie, dir string) Pocitac { return &pocitac{n, dir} }

func system32(meno string) string {
	d, err := windows.GetSystemDirectory()
	if err != nil {
		d = `C:\Windows\System32`
	}
	return filepath.Join(d, meno)
}

func winPriecinok() string { return filepath.Dir(filepath.Dir(system32("x"))) }

func programFiles() string {
	d, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return `C:\Program Files`
	}
	return d
}

func priecinok() string         { return filepath.Join(programFiles(), "FDC AjkaDesk") }
func exe(program string) string { return filepath.Join(programFiles(), program, program+".exe") }
func nastavenia(p string) string {
	return filepath.Join(winPriecinok(), `ServiceProfiles\LocalService\AppData\Roaming`, p, "config")
}

func spusti(do time.Duration, prog string, arg ...string) (string, int, error) {
	c, zrus := context.WithTimeout(context.Background(), do)
	defer zrus()
	x := exec.CommandContext(c, prog, arg...)
	x.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	b, err := x.CombinedOutput()
	kod := -1
	if x.ProcessState != nil {
		kod = x.ProcessState.ExitCode()
	}
	if c.Err() != nil {
		return string(b), kod, fmt.Errorf("%s: vypršal čas", filepath.Base(prog))
	}
	return string(b), kod, err
}

// ---------- služby

func sluzba(meno string, f func(*mgr.Service) error) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(meno)
	if err != nil {
		return err
	}
	defer s.Close()
	return f(s)
}

func nieJeSluzba(err error) bool { return errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) }

func stavSluzby(meno string) (stav svc.State, start uint32, err error) {
	err = sluzba(meno, func(s *mgr.Service) error {
		q, err := s.Query()
		if err != nil {
			return err
		}
		c, err := s.Config()
		stav, start = q.State, c.StartType
		return err
	})
	return
}

// VypnutaClovekom: „Zastaviť službu“ v okne programu službu zmaže a zapíše stop-service, správca ju môže zakázať vo Windowse.
// Pád programu ani jednu z týchto stôp nenechá.
func (p *pocitac) VypnutaClovekom(program string) bool {
	_, start, err := stavSluzby(program)
	if nieJeSluzba(err) || err == nil && start == mgr.StartDisabled {
		return true
	}
	b, _ := os.ReadFile(filepath.Join(nastavenia(program), program+"2.toml"))
	return hodnotaToml(string(b), "stop-service") == "y"
}

func (p *pocitac) Zastav(program string) error {
	err := sluzba(program, func(s *mgr.Service) error {
		s.Control(svc.Stop)
		for i := 0; i < 60; i++ {
			if q, err := s.Query(); err != nil {
				return err
			} else if q.State == svc.Stopped {
				return nil
			}
			time.Sleep(500 * time.Millisecond)
		}
		return errors.New("služba " + program + " sa nezastavila")
	})
	if err != nil && !nieJeSluzba(err) {
		return err
	}
	for i := 0; i < 20; i++ {
		spusti(20*time.Second, system32("taskkill.exe"), "/F", "/IM", program+".exe")
		if !bezi(program + ".exe") {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New(program + " sa nedá ukončiť")
}

// Spusti službu aj vtedy, keď ju niekto v okne programu zastavil. RustDesk ju vtedy celú zmaže a zapíše si stop-service.
func (p *pocitac) Spusti(program string) error {
	if err := p.zrusZastavenie(program); err != nil {
		return err
	}
	if _, start, err := stavSluzby(program); nieJeSluzba(err) {
		if err := vytvorSluzbu(program); err != nil {
			return err
		}
	} else if err == nil && start == mgr.StartDisabled {
		if err := nastavStart(program, mgr.StartAutomatic); err != nil {
			return err
		}
	}
	return sluzba(program, func(s *mgr.Service) error {
		q, err := s.Query()
		if err != nil {
			return err
		}
		if q.State != svc.Running && q.State != svc.StartPending {
			if err := s.Start(); err != nil {
				return err
			}
		}
		for i := 0; i < 60; i++ {
			if q, err = s.Query(); err != nil {
				return err
			}
			if q.State == svc.Running {
				return nil
			}
			time.Sleep(500 * time.Millisecond)
		}
		return errors.New("služba " + program + " sa nespustila")
	})
}

// zrusZastavenie: program si nastavenia drží v pamäti, preto sa pred zmenou zastaví.
func (p *pocitac) zrusZastavenie(program string) error {
	c := filepath.Join(nastavenia(program), program+"2.toml")
	b, err := os.ReadFile(c)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if t := bezZastavenia(string(b)); t != string(b) {
		if err := p.Zastav(program); err != nil {
			return err
		}
		return os.WriteFile(c, []byte(t), 0o600)
	}
	return nil
}

// vytvorSluzbu rovnako ako inštalačka.
func vytvorSluzbu(program string) error {
	if _, err := os.Stat(exe(program)); err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.CreateService(program, exe(program), mgr.Config{StartType: mgr.StartAutomatic, DisplayName: program + " Service"}, "--service")
	if err != nil {
		return fmt.Errorf("vytvorenie služby %s: %w", program, err)
	}
	return s.Close()
}

func nastavStart(meno string, typ uint32) error {
	return sluzba(meno, func(s *mgr.Service) error {
		c, err := s.Config()
		if err != nil {
			return err
		}
		c.StartType = typ
		return s.UpdateConfig(c)
	})
}

// Značka hovorí, že RustDesk sme vypli my. Služba sama to nepovie, vypnúť alebo zmazať ju mohol aj používateľ.
func (p *pocitac) znacka() string { return cesta(p.dir, "rustdesk-vypnuty") }

func (p *pocitac) VypniRustDesk() error {
	if err := os.WriteFile(p.znacka(), nil, 0o600); err != nil {
		return err
	}
	if err := nastavStart("RustDesk", mgr.StartDisabled); err != nil && !nieJeSluzba(err) {
		return err
	}
	p.skryOdkazy(true)
	return p.Zastav("RustDesk")
}

// ZapniRustDesk ho pri návrate spustí, aj keď predtým nebežal, aby počítač neostal bez prístupu.
func (p *pocitac) ZapniRustDesk() error {
	if err := nastavStart("RustDesk", mgr.StartAutomatic); err != nil && !nieJeSluzba(err) {
		return err
	}
	p.skryOdkazy(false)
	if err := p.Spusti("RustDesk"); err != nil {
		return err
	}
	if err := os.Remove(p.znacka()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// skryOdkazy odloží modré ikony RustDesku z plochy a ponuky Štart, aby nikto neotváral vypnutý program. Pri návrate ich vráti.
// Na odkazoch beh nestojí, pri chybe ostanú, kde boli.
func (p *pocitac) skryOdkazy(skry bool) {
	for _, o := range []struct {
		kde  *windows.KNOWNFOLDERID
		meno string
	}{{windows.FOLDERID_PublicDesktop, "RustDesk.lnk"}, {windows.FOLDERID_CommonPrograms, "RustDesk"}, {windows.FOLDERID_CommonStartup, "RustDesk Tray.lnk"}} {
		d, err := windows.KnownFolderPath(o.kde, 0)
		if err != nil {
			continue
		}
		z, na := filepath.Join(d, o.meno), cesta(p.dir, "odkaz "+o.meno)
		if !skry {
			z, na = na, z
		}
		if _, err := os.Stat(z); err == nil {
			os.RemoveAll(na)
			os.Rename(z, na)
		}
	}
}

func (p *pocitac) zmazOdkazy() {
	for _, m := range []string{"RustDesk.lnk", "RustDesk", "RustDesk Tray.lnk"} {
		os.RemoveAll(cesta(p.dir, "odkaz "+m))
	}
}

// ---------- čo je nainštalované

type balik struct{ kod, verzia, odinstaluj string }

func nainstalovane(nazov string) []balik {
	var r []balik
	for _, w := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, registry.READ|w)
		if err != nil {
			continue
		}
		mena, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, m := range mena {
			x, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\`+m, registry.READ|w)
			if err != nil {
				continue
			}
			d, _, _ := x.GetStringValue("DisplayName")
			v, _, _ := x.GetStringValue("DisplayVersion")
			u, _, _ := x.GetStringValue("UninstallString")
			x.Close()
			if d == nazov {
				r = append(r, balik{m, v, u})
			}
		}
	}
	return r
}

var styriCisla = regexp.MustCompile(`^(\d+\.\d+\.\d+)\.(\d+)$`)

func (p *pocitac) AjkaDesk() (string, bool) {
	b := nainstalovane("AjkaDesk")
	if len(b) == 0 {
		return "", false
	}
	v := styriCisla.ReplaceAllString(b[0].verzia, "$1-$2")
	if _, ok := casti(v); !ok {
		v = "0.0.0-0"
	}
	if _, err := os.Stat(exe("AjkaDesk")); err != nil {
		return v, false
	}
	s, _, err := stavSluzby("AjkaDesk")
	return v, err == nil && s == svc.Running
}

func (p *pocitac) RustDesk() StavRustDesk {
	if _, err := os.Stat(exe("RustDesk")); err != nil {
		return ZiadnyRustDesk
	}
	if _, err := os.Stat(p.znacka()); err == nil {
		return VypnutyRustDesk
	}
	b, _ := os.ReadFile(filepath.Join(nastavenia("RustDesk"), "RustDesk2.toml"))
	if hodnotaToml(string(b), "custom-rendezvous-server") == strings.ToLower(p.n.Server) {
		return NasRustDesk
	}
	return CudziRustDesk
}

var idTvar = regexp.MustCompile(`^[A-Za-z0-9_-]{6,32}$`)

func (p *pocitac) ID(program string) string {
	for i := 0; i < 3; i++ {
		o, _, _ := spusti(30*time.Second, exe(program), "--get-id")
		if o = strings.TrimSpace(o); idTvar.MatchString(o) {
			return o
		}
		time.Sleep(2 * time.Second)
	}
	return ""
}

// ---------- procesy

func bezi(meno string) bool {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), meno) {
			return true
		}
	}
	return false
}

var spojenie = regexp.MustCompile(`--(cm|connect|play|file-transfer|view-camera|port-forward|terminal|terminal-admin|rdp)\b`)

// PrebiehaSpojenie: počas cudzieho pripojenia beží --cm, počas vlastného okno --connect a podobne.
func (p *pocitac) PrebiehaSpojenie() bool {
	if !bezi("AjkaDesk.exe") && !bezi("RustDesk.exe") {
		return false
	}
	o, _, err := spusti(60*time.Second, system32(`WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-NonInteractive", "-Command",
		`Get-WmiObject Win32_Process -Filter "Name='AjkaDesk.exe' OR Name='RustDesk.exe'" | ForEach-Object { $_.CommandLine }`)
	return err != nil || spojenie.MatchString(o)
}

func (p *pocitac) ServerDostupny() bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(p.n.Server, "21116"), 10*time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// ---------- nastavenia

func kopiruj(z, kam string) error {
	a, err := os.Open(z)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := os.OpenFile(kam, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(b, a)
	if e := b.Sync(); err == nil {
		err = e
	}
	if e := b.Close(); err == nil {
		err = e
	}
	return err
}

func (p *pocitac) Zalohuj(program, kam string) error {
	t := kam + ".nova"
	os.RemoveAll(t)
	if err := os.MkdirAll(t, 0o700); err != nil {
		return err
	}
	for _, s := range []string{".toml", "2.toml"} {
		if err := kopiruj(filepath.Join(nastavenia(program), program+s), filepath.Join(t, program+s)); err != nil {
			return fmt.Errorf("záloha nastavení: %w", err)
		}
	}
	os.RemoveAll(kam)
	return os.Rename(t, kam)
}

func (p *pocitac) Obnov(program, odkial string) error {
	if err := os.MkdirAll(nastavenia(program), 0o700); err != nil {
		return err
	}
	for _, s := range []string{".toml", "2.toml"} {
		z := filepath.Join(odkial, program+s)
		if _, err := os.Stat(z); errors.Is(err, os.ErrNotExist) {
			continue // záloha patrí inému programu, jeho nastavenia sme nemenili
		}
		if err := kopiruj(z, filepath.Join(nastavenia(program), program+s)); err != nil {
			return err
		}
	}
	return nil
}

func (p *pocitac) PrenesNastavenia() error {
	z, kam := nastavenia("RustDesk"), nastavenia("AjkaDesk")
	if err := os.MkdirAll(kam, 0o700); err != nil {
		return err
	}
	for _, s := range []string{".toml", "2.toml"} {
		if err := kopiruj(filepath.Join(z, "RustDesk"+s), filepath.Join(kam, "AjkaDesk"+s)); err != nil {
			return fmt.Errorf("prenos nastavení: %w", err)
		}
	}
	return nil
}

func suborAjka() string { return filepath.Join(nastavenia("AjkaDesk"), "AjkaDesk.toml") }

func (p *pocitac) PripravOverenie() error {
	// Pred inštaláciou, lebo tá službu hneď spustí a voľbu by si načítala.
	if err := p.zrusZastavenie("AjkaDesk"); err != nil {
		return err
	}
	b, err := os.ReadFile(suborAjka())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.WriteFile(suborAjka(), []byte(bezPotvrdenia(string(b))), 0o600)
}

func (p *pocitac) ServerPotvrdil() bool {
	b, err := os.ReadFile(suborAjka())
	return err == nil && hodnotaToml(string(b), "key_confirmed") == "true"
}

// ---------- inštalácia

func msiexec(arg ...string) error {
	for i := 0; ; i++ {
		_, kod, err := spusti(15*time.Minute, system32("msiexec.exe"), arg...)
		switch {
		case err == nil || kod == 3010 || kod == 1641:
			return nil
		case kod == 1618 && i < 10: // práve sa inštaluje niečo iné
			time.Sleep(30 * time.Second)
		default:
			return fmt.Errorf("msiexec skončil s kódom %d", kod)
		}
	}
}

func (p *pocitac) Instaluj(msi string) error {
	l := cesta(p.dir, "instalacia.txt")
	if err := msiexec("/i", msi, "/qn", "/norestart", "/l*", l); err != nil {
		return err
	}
	return p.Spusti("AjkaDesk")
}

func (p *pocitac) Odinstaluj(msi string) error {
	if _, err := os.Stat(msi); err == nil {
		if msiexec("/x", msi, "/qn", "/norestart") == nil {
			return nil
		}
	}
	return odstran("AjkaDesk")
}

var kodProduktu = regexp.MustCompile(`^\{[0-9A-Fa-f-]{36}\}$`)

func odstran(nazov string) error {
	for _, b := range nainstalovane(nazov) {
		if kodProduktu.MatchString(b.kod) {
			if err := msiexec("/x", b.kod, "/qn", "/norestart"); err != nil {
				return err
			}
			continue
		}
		if _, _, err := spusti(5*time.Minute, exe(nazov), "--uninstall"); err != nil {
			return err
		}
	}
	if len(nainstalovane(nazov)) > 0 {
		return errors.New(nazov + " ostal nainštalovaný")
	}
	return nil
}

func (p *pocitac) OdstranRustDesk() error {
	err := odstran("RustDesk")
	if err == nil {
		p.zmazOdkazy()
		os.Remove(p.znacka())
	}
	if e := p.Spusti("AjkaDesk"); err == nil {
		err = e
	}
	return err
}

func (p *pocitac) Teraz() time.Time      { return time.Now() }
func (p *pocitac) Cakaj(d time.Duration) { time.Sleep(d) }

func verziaWindows() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}

func vlastnyOdtlacok() string {
	x, err := os.Executable()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(x)
	if err != nil {
		return ""
	}
	return sucet(b)
}

func skusSpustit(x string) error {
	o, _, err := spusti(time.Minute, x, "--skuska")
	if err != nil || strings.TrimSpace(o) != "ok" {
		return errors.New("nový strážca sa nespustil správne")
	}
	return nil
}

func zamkni(c string) (func(), error) {
	n, err := windows.UTF16PtrFromString(c)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(n, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}

// ---------- vlastná inštalácia

const ulohaXML = `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<RegistrationInfo><Description>FDC: aktualizuje a stráži AjkaDesk</Description></RegistrationInfo>
<Triggers>
<BootTrigger><Delay>PT5M</Delay></BootTrigger>
<CalendarTrigger><Repetition><Interval>PT1H</Interval><Duration>P1D</Duration></Repetition><StartBoundary>2026-01-01T00:%02d:00</StartBoundary><ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay></CalendarTrigger>
</Triggers>
<Principals><Principal id="A"><UserId>S-1-5-18</UserId><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
<Settings><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><StartWhenAvailable>true</StartWhenAvailable><ExecutionTimeLimit>PT3H</ExecutionTimeLimit><Enabled>true</Enabled></Settings>
<Actions Context="A"><Exec><Command>%s</Command><Arguments>--beh</Arguments></Exec></Actions>
</Task>`

func instalujSeba(subor string) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("spusti ako správca")
	}
	if len(doverovane()) == 0 {
		return errors.New("tento strážca nemá podpisové kľúče")
	}
	if v := windows.RtlGetVersion(); v.MajorVersion < 6 || v.MajorVersion == 6 && v.MinorVersion < 1 {
		return errors.New("Windows je príliš starý")
	}
	if strings.Contains(strings.ToLower(os.Getenv("PROCESSOR_ARCHITECTURE")), "arm") {
		return errors.New("AjkaDesk je zatiaľ iba pre procesory x64")
	}
	var n Nastavenie
	if err := nacitajJSON(subor, &n); err != nil {
		return err
	}
	if err := n.over(); err != nil {
		return err
	}
	d := priecinok()
	if _, err := os.Stat(cesta(d, "rucny-navrat")); err == nil {
		return errVrateny
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	// V priečinku je kľúč a záloha nastavení, čítať ich smie iba SYSTEM a správcovia.
	if o, _, err := spusti(time.Minute, system32("icacls.exe"), d, "/inheritance:r", "/grant:r", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F"); err != nil {
		return fmt.Errorf("práva priečinka: %s", o)
	}
	if err := ulozJSON(cesta(d, "nastavenie.json"), n); err != nil {
		return err
	}
	ja, err := os.Executable()
	if err != nil {
		return err
	}
	ciel := cesta(d, "AjkaDesk-strazca.exe")
	// Pri opakovaní už môže bežať novší, vtedy sa mení iba nastavenie.
	if !strings.EqualFold(ja, ciel) && skusSpustit(ciel) != nil {
		if err := kopiruj(ja, ciel); err != nil {
			return err
		}
	}
	var x strings.Builder
	xml.EscapeText(&x, []byte(ciel))
	h := sucet([]byte(n.ID))
	minuta := (int(h[0])*16 + int(h[1])) % 60 // počítače sa nepýtajú všetky naraz
	t := cesta(d, "uloha.xml")
	u := utf16.Encode([]rune("\ufeff" + fmt.Sprintf(ulohaXML, minuta, x.String())))
	b := make([]byte, 0, len(u)*2)
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	if err := os.WriteFile(t, b, 0o600); err != nil {
		return err
	}
	defer os.Remove(t)
	if o, _, err := spusti(time.Minute, system32("schtasks.exe"), "/Create", "/TN", uloha, "/XML", t, "/F"); err != nil {
		return fmt.Errorf("naplánovaná úloha: %s", o)
	}
	fmt.Println("ok")
	return nil
}

// navratNaRustDesk ručne vráti pôvodný RustDesk a strážcu vypne. Značka zabráni tomu, aby ho DesktopInfo hneď nainštaloval znova.
func navratNaRustDesk() error {
	d := priecinok()
	odomkni, err := zamkni(cesta(d, "zamok"))
	if err != nil {
		return errors.New("strážca alebo technik práve pracuje, skús to o pár minút (treba byť správca)")
	}
	defer func() {
		if odomkni != nil {
			odomkni()
		}
	}()
	var n Nastavenie
	if err := nacitajJSON(cesta(d, "nastavenie.json"), &n); err != nil {
		return err
	}
	st := &Stav{}
	if err := nacitajJSON(cesta(d, "stav.json"), st); err != nil {
		return err
	}
	p := &pocitac{n, d}
	if p.RustDesk() != VypnutyRustDesk {
		return errors.New("odložený RustDesk tu nie je, nič nemením")
	}
	if err := vratPristup(d); err != nil {
		return err
	}
	s := &Strazca{p: p, dir: d, stav: st, uloz: func() error { return ulozJSON(cesta(d, "stav.json"), st) }}
	st.Predosla = ""
	if err := s.naPredoslu(errors.New("návrat na príkaz človeka pri počítači")); err != nil {
		return err
	}
	if p.RustDesk() != NasRustDesk {
		return errors.New("návrat sa nedokončil: " + st.Text)
	}
	if err := os.WriteFile(cesta(d, "rucny-navrat"), nil, 0o600); err != nil {
		return err
	}
	odomkni()
	odomkni = nil
	if err := odinstalujSeba(); err != nil {
		return err
	}
	fmt.Println("ok, RustDesk je späť a AjkaDesk sa sem sám nevráti")
	return nil
}

func odinstalujSeba() error {
	if o, _, err := spusti(time.Minute, system32("schtasks.exe"), "/Delete", "/TN", uloha, "/F"); err != nil {
		return fmt.Errorf("naplánovaná úloha: %s", o)
	}
	// Zapnutý prístup má pôvodné trvalé heslo odložené, bez služby by ho nemal kto vrátiť.
	if err := vratPristup(priecinok()); err != nil {
		return fmt.Errorf("pôvodné nastavenia prístupu: %w", err)
	}
	return nil
}
