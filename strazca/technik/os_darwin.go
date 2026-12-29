package main

import (
	"encoding/hex"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func programy() []string {
	return []string{"/Applications/AjkaDesk.app/Contents/MacOS/AjkaDesk", "/Applications/RustDesk.app/Contents/MacOS/RustDesk"}
}

const polozka = "FDC Technik"

// Príkaz ide cez vstup, nie cez argumenty, aby kľúč nebol v zozname bežiacich programov.
func ulozKluc(k []byte) error {
	c := exec.Command("/usr/bin/security", "-i")
	c.Stdin = strings.NewReader(`add-generic-password -U -a helpdesk -s "` + polozka + `" -w ` + hex.EncodeToString(k) + "\n")
	if err := c.Run(); err != nil {
		return err
	}
	b, err := nacitajKluc() // security -i chybu príkazu nehlási
	if err == nil && string(b) != string(k) {
		err = os.ErrInvalid
	}
	return err
}

func nacitajKluc() ([]byte, error) {
	b, err := exec.Command("/usr/bin/security", "find-generic-password", "-a", "helpdesk", "-s", polozka, "-w").Output()
	if err != nil {
		return nil, err
	}
	return hex.DecodeString(strings.TrimSpace(string(b)))
}

func zmazKluc() {
	exec.Command("/usr/bin/security", "delete-generic-password", "-a", "helpdesk", "-s", polozka).Run()
}

func poSpusteni() {
	x, err := os.Executable()
	d, e := os.UserHomeDir()
	if err != nil || e != nil || !strings.HasPrefix(x, "/Applications/") {
		return // kým nie je v Aplikáciách, po prihlásení ho nespúšťať
	}
	d = filepath.Join(d, "Library", "LaunchAgents")
	os.MkdirAll(d, 0o755)
	var c strings.Builder
	xml.EscapeText(&c, []byte(x))
	os.WriteFile(filepath.Join(d, "sk.fdc.technik.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>Label</key><string>sk.fdc.technik</string><key>ProgramArguments</key><array><string>`+c.String()+`</string><string>--ticho</string></array><key>RunAtLoad</key><true/></dict></plist>
`), 0o644)
}
