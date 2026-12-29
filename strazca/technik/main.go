// Okno technika: potvrdí prístup kódom 2FA a otvorí AjkaDesk s jednorazovým heslom.
// Beží na pozadí, okno je stránka na 127.0.0.1 a otvorí sa samo, keď príde žiadosť. Heslo k počítaču sa nikdy neukáže ani nezapíše.
package main

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const verzia = "1.0"

//go:embed okno.html
var stranka []byte

type okno struct {
	t     *technik
	token string
	addr  string
	konci chan struct{}
}

func nahodne(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func main() {
	d, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	d = filepath.Join(d, "FDC Technik")
	if err := os.MkdirAll(d, 0o700); err != nil {
		log.Fatal(err)
	}
	ticho := len(os.Args) > 1 && os.Args[1] == "--ticho" // na pozadí, aj po prihlásení
	bezi := filepath.Join(d, "okno.txt")
	if b, err := os.ReadFile(bezi); err == nil && zije(string(b)) {
		if !ticho {
			otvor(string(b))
		}
		return
	}
	if !ticho {
		// Program beží ako samostatná kópia na pozadí. Mac by pri ďalšom ťuknutí na bežiacu aplikáciu nič neotvoril.
		x, err := os.Executable()
		if err == nil {
			err = exec.Command(x, "--ticho").Start()
		}
		if err != nil {
			log.Fatal(err)
		}
		for i := 0; i < 50; i++ {
			time.Sleep(200 * time.Millisecond)
			if b, err := os.ReadFile(bezi); err == nil && zije(string(b)) {
				otvor(string(b))
				return
			}
		}
		log.Fatal("program sa nespustil")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	o := &okno{t: novyTechnik(filepath.Join(d, "spojenie.json")), token: nahodne(24), addr: l.Addr().String(), konci: make(chan struct{}, 1)}
	link := "http://" + o.addr + "/?t=" + o.token
	o.t.ukaz = func() { otvor(link) }
	s := &http.Server{Handler: o.cesty(), ReadHeaderTimeout: 10 * time.Second}
	go s.Serve(l)
	if err := os.WriteFile(bezi, []byte(link), 0o600); err != nil {
		log.Fatal(err)
	}
	poSpusteni()
	go o.t.slucka()
	<-o.konci
	time.Sleep(300 * time.Millisecond) // nech stránka dostane odpoveď
	os.Remove(bezi)
}

func zije(link string) bool {
	if !strings.HasPrefix(link, "http://127.0.0.1:") {
		return false
	}
	r, err := (&http.Client{Timeout: 2 * time.Second}).Get(link)
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == 200
}

func otvor(l string) {
	switch runtime.GOOS {
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", l).Start()
	case "darwin":
		exec.Command("open", l).Start()
	default:
		exec.Command("xdg-open", l).Start()
	}
}

func (o *okno) cesty() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := r.Header.Get("X-Token")
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			t = r.URL.Query().Get("t")
		}
		if g := r.Header.Get("Origin"); r.Host != o.addr || g != "" && g != "http://"+o.addr || subtle.ConstantTimeCompare([]byte(t), []byte(o.token)) != 1 {
			http.Error(w, "Otvor program znova.", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			h.Set("Content-Type", "text/html; charset=utf-8")
			h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
			h.Set("Referrer-Policy", "no-referrer")
			w.Write(stranka)
			return
		}
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var q struct{ Adresa, Kod, ID string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&q); err != nil {
			http.Error(w, "zlá požiadavka", http.StatusBadRequest)
			return
		}
		var err error
		switch r.URL.Path {
		case "/stav":
		case "/sparuj":
			err = o.t.sparuj(q.Adresa, q.Kod)
		case "/odpoj":
			err = o.t.zabudni()
		case "/totp":
			err = o.t.totp(q.Kod)
		case "/kody-mam":
			o.t.kodyMam()
		case "/potvrd":
			err = o.t.potvrd(q.ID, q.Kod)
		case "/odmietni":
			err = o.t.odmietni(q.ID)
		case "/skonci":
			err = o.t.skonci(q.ID)
		case "/ukonci":
			if o.t.pracuje() {
				err = errors.New("najprv skonči otvorený prístup")
			} else {
				select {
				case o.konci <- struct{}{}:
				default:
				}
			}
		default:
			http.NotFound(w, r)
			return
		}
		v := o.t.pohlad()
		if err != nil {
			v.Chyba = veta(err.Error())
		}
		h.Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	})
}

func veta(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return ""
	}
	return strings.ToUpper(string(r[:1])) + strings.TrimSuffix(string(r[1:]), ".") + "."
}
