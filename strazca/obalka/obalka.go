// Package obalka je šifrovaná reč s HelpDeskom (obálka FDC1), spoločná pre strážcu a okno technika.
package obalka

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
)

const (
	Hore = "hore" // k HelpDesku
	Dole = "dole"
)

var errZla = errors.New("správa nie je platná")

func mac(k []byte, casti ...[]byte) []byte {
	h := hmac.New(sha256.New, k)
	for _, c := range casti {
		h.Write(c)
	}
	return h.Sum(nil)
}

// Odvod je HMAC-SHA256(kľúč, účel).
func Odvod(k []byte, ucel string) []byte { return mac(k, []byte(ucel)) }

func Podpis(k []byte, t string) string { return hex.EncodeToString(Odvod(k, t)) }

func Sucet(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func Rovnake(a, b string) bool { return hmac.Equal([]byte(a), []byte(b)) }

func Zabal(k []byte, smer, id string, js, data []byte) []byte {
	iv := make([]byte, 16)
	if _, err := rand.Read(iv); err != nil {
		panic(err)
	}
	return zabalIV(k, smer, id, js, data, iv)
}

func zabalIV(k []byte, smer, id string, js, data, iv []byte) []byte {
	t := binary.BigEndian.AppendUint32(nil, uint32(len(js)))
	t = append(append(t, js...), data...)
	n := 16 - len(t)%16
	for i := 0; i < n; i++ {
		t = append(t, byte(n))
	}
	c, err := aes.NewCipher(Odvod(k, "enc|"+smer))
	if err != nil {
		panic(err)
	}
	cipher.NewCBCEncrypter(c, iv).CryptBlocks(t, t)
	o := append(append([]byte("FDC1"), iv...), t...)
	return append(o, mac(Odvod(k, "mac|"+smer), []byte(id), o)...)
}

func Rozbal(k []byte, smer, id string, b []byte) (js, data []byte, err error) {
	if len(b) < 4+16+16+32 || string(b[:4]) != "FDC1" {
		return nil, nil, errZla
	}
	o, m := b[:len(b)-32], b[len(b)-32:]
	if !hmac.Equal(m, mac(Odvod(k, "mac|"+smer), []byte(id), o)) || (len(o)-20)%16 != 0 {
		return nil, nil, errZla
	}
	c, err := aes.NewCipher(Odvod(k, "enc|"+smer))
	if err != nil {
		return nil, nil, err
	}
	t := make([]byte, len(o)-20)
	cipher.NewCBCDecrypter(c, o[4:20]).CryptBlocks(t, o[20:])
	n := int(t[len(t)-1])
	if n < 1 || n > 16 || len(t)-n < 4 {
		return nil, nil, errZla
	}
	t = t[:len(t)-n]
	d := binary.BigEndian.Uint32(t)
	if uint64(d) > uint64(len(t)-4) {
		return nil, nil, errZla
	}
	return t[4 : 4+d], t[4+d:], nil
}
