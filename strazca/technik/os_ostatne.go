//go:build !windows && !darwin

package main

import "errors"

// Iba aby sa dali spúšťať skúšky.
func programy() []string           { return nil }
func ulozKluc([]byte) error        { return errors.New("iba vo Windowse a na Macu") }
func nacitajKluc() ([]byte, error) { return nil, errors.New("iba vo Windowse a na Macu") }
func zmazKluc()                    {}
func poSpusteni()                  {}
