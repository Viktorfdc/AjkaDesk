"""Vyrobí ikony z obrázka Ajky. Tvár sa neupravuje, iba oreže do kruhu a zmenší.
Iba ikona pri hodinách (16 px) má písmeno A na farbe programu, tvár by tam čitateľná nebola.
python3 ikony.py OBRAZOK VYSTUP FARBA"""
import base64, struct, sys
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont, ImageFilter

VYREZ = (70, 0, 570, 500)       # tvár v obrázku 640 x 640
PISMO = str(Path(__file__).parent / "pismo/DejaVuSans-Bold.ttf")   # vlastná kópia, na Windowse nie je


def kruh(obr, n):
    v = 4
    m = Image.new("L", (n * v, n * v), 0)
    ImageDraw.Draw(m).ellipse((0, 0, n * v - 1, n * v - 1), fill=255)
    o = obr.crop(VYREZ).resize((n, n), Image.LANCZOS).convert("RGBA")
    if n <= 64:
        o = o.filter(ImageFilter.UnsharpMask(0.6, 60, 0))
    o.putalpha(m.resize((n, n), Image.LANCZOS))
    return o


def pismeno(n, farba):
    v = 8
    o = Image.new("RGBA", (n * v, n * v), (0, 0, 0, 0))
    d = ImageDraw.Draw(o)
    d.ellipse((0, 0, n * v - 1, n * v - 1), fill="#" + farba)
    d.text((n * v / 2, n * v * 0.48), "A", font=ImageFont.truetype(PISMO, int(n * v * 0.72)), fill="white", anchor="mm")
    return o.resize((n, n), Image.LANCZOS)


def ico(cesta, obr, velkosti):
    o = [kruh(obr, n) for n in velkosti]
    o[-1].save(cesta, format="ICO", sizes=[(n, n) for n in velkosti], append_images=o[:-1])


def ico_bmp(cesta, o):
    """Jednoduchá ikona BMP aj s maskou, rovnaký tvar ako pôvodná."""
    n = o.width
    bod = o.transpose(Image.FLIP_TOP_BOTTOM).tobytes("raw", "BGRA")
    data = struct.pack("<IiiHHIIiiII", 40, n, n * 2, 1, 32, 0, len(bod), 0, 0, 0, 0) + bod + bytes((n + 31) // 32 * 4 * n)
    cesta.write_bytes(struct.pack("<HHH", 0, 1, 1) + struct.pack("<BBBBHHII", n, n, 0, 0, 1, 32, len(data), 22) + data)


def main():
    obr, von, farba = Image.open(sys.argv[1]).convert("RGB"), Path(sys.argv[2]), sys.argv[3]
    von.mkdir(parents=True, exist_ok=True)
    ico(von / "icon.ico", obr, [16, 20, 24, 32, 40, 48, 64, 96, 128, 256])
    # Ikona pri hodinách má v RustDesku jedinú veľkosť 32 px a Windows ju zmenší na 16 až 24, preto písmeno.
    ico_bmp(von / "tray-icon.ico", pismeno(32, farba))
    kruh(obr, 500).save(von / "icon.png")
    for n in (32, 64, 128, 256):
        kruh(obr, n).save(von / ("%d.png" % n))
    kruh(obr, 240).save(von / "logo.png")
    # Náhradné logo okna, v RustDesku modré.
    (von / "icon.svg").write_text('<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 128 128"><image width="128" height="128" xlink:href="data:image/png;base64,%s"/></svg>\n' % base64.b64encode((von / "128.png").read_bytes()).decode())


main()
