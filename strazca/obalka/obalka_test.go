package obalka

import (
	"encoding/hex"
	"strings"
	"testing"
)

// Kontrolné hodnoty z ROZHRANIE HelpDesku.
func TestKontrolneHodnoty(t *testing.T) {
	k, iv := make([]byte, 32), make([]byte, 16)
	for i := range k {
		k[i] = byte(i)
	}
	for i := range iv {
		iv[i] = byte(i)
	}
	id := "0123456789abcdef0123456789abcdef"
	js := []byte(`{"typ": "klienti", "uuid": "` + strings.Repeat("a", 32) + `"}`)
	b := zabalIV(k, Hore, id, js, nil, iv)
	if hex.EncodeToString(b) != "46444331000102030405060708090a0b0c0d0e0f8f664b10fec299c53b5cba3e39a86d3ba5c69d415ee0bbf8e647d3b29ab2dab8ea9ecec6774d7ee787e9c8926242bb7138c6fd70ee08288651c685274ce93b67a9ddcf8206186845d23a659fe06a6288832712caee1917b8d5a6bb0e92a83146aed1c757af8335fbf680337b383c5427" {
		t.Fatal(hex.EncodeToString(b))
	}
	if p := Podpis(Odvod(k, "web"), "vloz|"+id+"|1798500000|"+Sucet(b)); p != "4f1bec30409f489140ee855c63e6168e8fdebf62a1afa3468916e609d12e184f" {
		t.Fatal(p)
	}
	b = Zabal(k, Dole, id, js, []byte("data"))
	if j, d, err := Rozbal(k, Dole, id, b); err != nil || string(j) != string(js) || string(d) != "data" {
		t.Fatal(err)
	}
	if _, _, err := Rozbal(k, Hore, id, b); err == nil {
		t.Fatal("iný smer prešiel")
	}
	for i := range b {
		z := append([]byte{}, b...)
		z[i] ^= 1
		if _, _, err := Rozbal(k, Dole, id, z); err == nil {
			t.Fatal("zmenený bajt prešiel", i)
		}
	}
}
