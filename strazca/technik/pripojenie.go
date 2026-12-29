package main

import (
	"errors"
	"os"
	"os/exec"
)

func spustiAjkaDesk(id, heslo string) error {
	for _, p := range programy() {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		// Zoznam argumentov, nikdy cez shell ani odkaz.
		c := exec.Command(p, "--connect", id, "--password", heslo)
		if c.Start() != nil {
			return errors.New("AjkaDesk sa nepodarilo otvoriť") // bez príkazu, je v ňom heslo
		}
		go c.Wait()
		return nil
	}
	return errors.New("na tomto počítači nie je AjkaDesk")
}
