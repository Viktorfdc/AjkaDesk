package main

import "testing"

func TestRiadky(t *testing.T) {
	a := "enc_id = 'x'\npassword = '00abc='\nsalt = 'q'\n\n[options]\npassword = 'iny'\n'approve-mode' = 'click'\n\n[dalsie]\na = 1\n"
	if surovy(a, "", "password") != "'00abc='" || surovy(a, "options", "approve-mode") != "'click'" || surovy(a, "dalsie", "b") != "" {
		t.Fatal("čítanie")
	}
	b := zmenRiadok(a, "", "password", "")
	b = zmenRiadok(b, "options", "approve-mode", "'password'")
	if b != "enc_id = 'x'\nsalt = 'q'\n\n[options]\npassword = 'iny'\napprove-mode = 'password'\n\n[dalsie]\na = 1\n" {
		t.Fatal(b)
	}
	b = zmenRiadok(b, "", "password", "'00abc='")
	if surovy(b, "", "password") != "'00abc='" || surovy(b, "options", "password") != "'iny'" {
		t.Fatal(b)
	}
	if c := zmenRiadok("a = 1\n", "options", "b", "'2'"); surovy(c, "options", "b") != "'2'" || surovy(c, "", "a") != "1" {
		t.Fatal(c)
	}
}
