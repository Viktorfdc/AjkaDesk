package main

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func programy() []string {
	d, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return nil
	}
	return []string{filepath.Join(d, "AjkaDesk", "AjkaDesk.exe")}
}

func suborKluca() string {
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "FDC Technik", "kluc.dpapi")
}

func dpapi(b []byte, zamkni bool) ([]byte, error) {
	if len(b) == 0 {
		return nil, errors.New("prázdne údaje")
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	var err error
	if zamkni {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte{}, unsafe.Slice(out.Data, out.Size)...), nil
}

func ulozKluc(k []byte) error {
	b, err := dpapi(k, true)
	if err != nil {
		return err
	}
	return os.WriteFile(suborKluca(), b, 0o600)
}

func nacitajKluc() ([]byte, error) {
	b, err := os.ReadFile(suborKluca())
	if err != nil {
		return nil, err
	}
	return dpapi(b, false)
}

func zmazKluc() { os.Remove(suborKluca()) }

// poSpusteni: po prihlásení má program bežať, inak by žiadosť nebolo kde potvrdiť.
func poSpusteni() {
	x, err := os.Executable()
	if err != nil {
		return
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	k.SetStringValue("FDC Technik", `"`+x+`" --ticho`)
}
