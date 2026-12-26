#!/bin/sh
# Crea il pacchetto installabile: ./crea_deb.sh [cartella di uscita]
set -e
umask 022
cd "$(dirname "$0")"
ID=it.copiasicura.CopiaSicura
VER=1.0.0
OUT="${1:-.}"
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1798243200}" # date fisse: pacchetto riproducibile
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
chmod 755 "$T"
install -d "$T/DEBIAN" "$T/usr/bin" "$T/usr/share/copiasicura"
install -m644 motore.py "$T/usr/share/copiasicura/motore.py"
install -m755 copiasicura.py "$T/usr/share/copiasicura/copiasicura.py"
ln -s ../share/copiasicura/copiasicura.py "$T/usr/bin/copiasicura"
install -Dm644 $ID.desktop "$T/usr/share/applications/$ID.desktop"
install -Dm644 $ID.svg "$T/usr/share/icons/hicolor/scalable/apps/$ID.svg"
install -d "$T/usr/share/doc/copiasicura"
cat > "$T/usr/share/doc/copiasicura/copyright" <<FINE
Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/
Upstream-Name: CopiaSicura
Source: https://github.com/plotter-penguin/copiasicura

Files: *
Copyright: 2026 plotter-penguin
License: GPL-2
 On Debian systems the full text of the GNU General Public License
 version 2 is in /usr/share/common-licenses/GPL-2.
FINE
cat > "$T/DEBIAN/control" <<FINE
Package: copiasicura
Version: $VER
Section: utils
Priority: optional
Architecture: all
Depends: python3 (>= 3.10), python3-gi, gir1.2-gtk-4.0 (>= 4.10), gir1.2-adw-1 (>= 1.5)
Maintainer: plotter-penguin <plotter-penguin@users.noreply.github.com>
Homepage: https://github.com/plotter-penguin/copiasicura
Description: Copia e aggiorna una cartella senza cancellare nulla
 Copia unidirezionale da una cartella di origine a una di destinazione.
 L'origine viene solo letta, in destinazione non si cancella mai nulla e un
 file esistente viene sostituito solo da uno piu' recente.
FINE
find "$T" -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
dpkg-deb --root-owner-group --build "$T" "$OUT/copiasicura_${VER}_all.deb"
