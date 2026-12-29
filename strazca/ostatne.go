//go:build !windows

package main

import "errors"

// Iba aby sa dali spúšťať skúšky mimo Windowsu.
func novyPocitac(Nastavenie, string) Pocitac { return nil }
func verziaWindows() string                  { return "" }
func vlastnyOdtlacok() string                { return "" }
func skusSpustit(string) error               { return nil }
func priecinok() string                      { return "." }
func instalujSeba(string) error              { return errors.New("iba vo Windowse") }
func zabezpecSluzbu(string) error            { return nil }
func vratPristup(string) error               { return nil }
func sluzbaBeh(string) error                 { return errors.New("iba vo Windowse") }
func stavPristupu(string) string             { return "" }
func navratNaRustDesk() error                { return errors.New("iba vo Windowse") }
func odinstalujSeba() error                  { return errors.New("iba vo Windowse") }
func zamkni(string) (func(), error)          { return func() {}, nil }
