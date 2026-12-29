#!/bin/bash
# Raz: vytvorí dva podpisové kľúče AjkaDesku na tomto Macu. Heslo zadáš a zapíšeš si ho ty, nikam sa neposiela.
set -euo pipefail
umask 077
D="${FDC_PODPIS:-$HOME/FDC-podpis}"
mkdir -p "$D"
for k in hlavny zalozny; do
  if [ -e "$D/ajkadesk-$k.key" ]; then echo "⛔ $D/ajkadesk-$k.key už existuje, nič nemením."; exit 1; fi
done
echo "Vytvorím dva kľúče: hlavný na bežné podpisovanie a záložný na výmenu hlavného."
echo "Každému daj iné dlhé heslo a obe si zapíš na papier. Pri písaní sa nezobrazujú."
for k in hlavny zalozny; do
  echo; echo "== Kľúč: $k (heslo zadáš dvakrát, potom ešte raz na kontrolu) =="
  openssl genrsa -aes256 -out "$D/.ajkadesk-$k.tmp" 3072
  openssl rsa -in "$D/.ajkadesk-$k.tmp" -pubout -out "$D/ajkadesk-$k.pem"
  mv "$D/.ajkadesk-$k.tmp" "$D/ajkadesk-$k.key"
done
echo
echo "✅ Hotovo. Do chatu pošli iba tieto dva VEREJNÉ kľúče, tajné nie sú:"
cat "$D/ajkadesk-hlavny.pem" "$D/ajkadesk-zalozny.pem"
echo
echo "Teraz: zašifrovanú zálohu priečinka $D daj na Google. Keď tam bude, súbor ajkadesk-zalozny.key z Macu zmaž."
