<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
# Vendored assets

Nothing in this directory may be fetched at runtime: no CDN, no remote font,
no external stylesheet. Everything
a browser loads is served out of the embedded filesystem, so it has to be
committed to this repository. Most of it goes out under `/assets/` and lives
here; the two typefaces are the exception and live in the theme that uses them
— see `## Schriften` below for where and why.

## htmx.min.js

| | |
|---|---|
| Version | 2.0.11 |
| Source | `https://registry.npmjs.org/htmx.org/-/htmx.org-2.0.11.tgz`, path `package/dist/htmx.min.js` |
| Size | 52182 bytes |
| SHA-256 | `d6fdc75f204e6bdefa99b69bf1e6d4ac69b8a364f77929f45c13476b4000f717` |
| Lizenz | 0BSD (Zero-Clause BSD). Das Feld `license` der npm-Metadaten sagt `0BSD`, und `package/LICENSE` desselben Tarballs trägt den Text „Zero-Clause BSD“ |
| Lizenztext | `package/LICENSE` des Tarballs, unverändert als `htmx.LICENSE` neben `htmx.min.js`, SHA-256 `d3d2456f76414f2456104660ebd65aff1c04cd7966b942bdabd63f3cdb316a38` |
| Tarball SHA-512 | `Thx/WtpeOQqSrqBCw/A1cwGJGg4UrVa3+sW0GmrM3p4gJgO89ecH4qtbnyzDDWFvBTqjnIMCgELTNt636dtamA==` |

The tarball hash above is the `dist.integrity` value published in the npm
registry metadata — the same check `npm install` performs. It was verified
against the downloaded archive before the file was extracted.

This file was a 47-byte placeholder comment from the commit that created it
until it was vendored, which meant every `hx-*` attribute in the admin UI was
inert in a browser while looking correct in the source. The admin therefore does
not depend on it: every state-changing control carries a plain `method`/`action`
pair and htmx is progressive enhancement on top. `internal/web/nojs_test.go`
enforces that, so this file can be removed again without breaking anything.

### Updating

```bash
V=2.0.11   # target version
curl -sS "https://registry.npmjs.org/htmx.org/${V}" \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["dist"]["integrity"])'

curl -sSfL -o htmx.tgz "https://registry.npmjs.org/htmx.org/-/htmx.org-${V}.tgz"
openssl dgst -sha512 -binary htmx.tgz | openssl base64 -A   # must match the integrity value

tar xzf htmx.tgz package/dist/htmx.min.js package/LICENSE
cp package/dist/htmx.min.js cmd/holzcloud/assets/htmx.min.js
cp package/LICENSE cmd/holzcloud/assets/htmx.LICENSE
sha256sum cmd/holzcloud/assets/htmx.min.js cmd/holzcloud/assets/htmx.LICENSE   # record both in this file
```

Then update the table above, run `go run ./tools/licenses` (the notices carry
the new version and the licence text) and `go test ./...`.

## Schriften

**Die vier Dateien liegen nicht in diesem Verzeichnis.** Sie gehören zur
Vorlage `holzcloud` und stehen in
`cmd/holzcloud/templates/public/holzcloud/fonts/`; verzeichnet sind sie hier,
weil hier steht, was von dritter Seite in dieses Repository gekommen ist.

Der Grund für den Ort: `/assets/` wird von `http.FileServer` bedient. Gos
eingebaute MIME-Tabelle kennt `.woff2` nicht, und eine Datei aus einer
`embed.FS` meldet einen ModTime von null — dieselben vier Dateien gingen von
dort also ohne Typ und ohne Zwischenspeicher-Kopfzeilen hinaus und würden bei
jedem Seitenwechsel neu geholt, 83 KB, auf einer schmalen Leitung. Über `/t/` geht
`internal/web/asset.go` und setzt `font/woff2`, `X-Content-Type-Options:
nosniff` und `Cache-Control: public, max-age=31536000, immutable`. Zudem
dokumentiert TEMPLATE-SPEC §2.1 genau diese Form für eine Vorlage mit eigener
Schrift, und die Vorlage bleibt damit ein gültiges Archiv, das sich auf jeder
Installation hochladen lässt.

Beide Familien sind variabel: eine Datei je Teilmenge trägt jedes Gewicht der
Achse. Deshalb steht in `style.css` ein `font-weight`-BEREICH und nicht ein
`@font-face` je Schnitt. Nur `latin` und `latin-ext` sind übernommen.

**Manrope liegt an DREI Orten**, byteweise identisch und mit denselben SHA-256
aus der Tabelle unten: in `cmd/holzcloud/templates/public/holzcloud/fonts/`, in
`cmd/holzcloud/templates/public/weide/fonts/` und in
`cmd/holzcloud/templates/public/rudel/fonts/`. Das ist Absicht und keine
vergessene Kopie. Eine Vorlage muss als Archiv für sich stehen: wer sie
herunterlädt und auf einer anderen Installation hochlädt, bekommt sonst eine
Vorlage, die ihre eigene Schrift nicht mitbringt — und `/t/fonts/…` zeigt immer
in die Vorlage, die gerade ausgeliefert wird, nie in eine andere. Ein Symlink
oder ein Verweis über Verzeichnisgrenzen hinweg wäre im Archiv genauso kaputt.
Wer die Dateien austauscht, muss ALLE DREI Orte anfassen; der Prüfbefehl dafür
steht unter *Updating*. JetBrains Mono bleibt bei `holzcloud` allein — weder
`weide` noch `rudel` benutzt eine Schrift fester Breite.

### Manrope

| | |
|---|---|
| Version | variabel, `wght` 200–800 |
| Anfrage | `https://fonts.googleapis.com/css2?family=Manrope:wght@200..800&display=swap` |
| Teilmenge `latin` | `https://fonts.gstatic.com/s/manrope/v20/xn7gYHE41ni1AdIRggexSvfedN4.woff2` |
| Teilmenge `latin-ext` | `https://fonts.gstatic.com/s/manrope/v20/xn7gYHE41ni1AdIRggmxSvfedN62Zw.woff2` |
| `manrope-latin.woff2` | 24576 bytes, SHA-256 `e310b55a7fd9677f5e3555e6c6c4d064fa1f1d24393f0ddbe217cea12a8c432f` |
| `manrope-latin-ext.woff2` | 15240 bytes, SHA-256 `ce093b341d9c10658ee1eaa85c5f8042ff3307bc6ccfc5f405616eb437f0009e` |
| Lizenz | SIL Open Font License 1.1, ohne Reserved Font Name |
| Lizenztext | `OFL-Manrope.txt`, `https://raw.githubusercontent.com/google/fonts/16c2976c68c3137c09c69c8e9d3deada699d157e/ofl/manrope/OFL.txt` (der letzte Commit von google/fonts, der die Datei berührt hat), 4387 bytes, SHA-256 `58172e0c0fac2cda8a37b348164bb55e44b0e69051e557e92b1d3f6910141f7b`; liegt in `fonts/` von `holzcloud`, `weide` und `rudel` |

### JetBrains Mono

| | |
|---|---|
| Version | variabel, `wght` 400–500 |
| Anfrage | `https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400..500&display=swap` |
| Teilmenge `latin` | `https://fonts.gstatic.com/s/jetbrainsmono/v24/tDbv2o-flEEny0FZhsfKu5WU4zr3E_BX0PnT8RD8yKwBNntkaToggR7BYRbKPxDcwgknk-4.woff2` |
| Teilmenge `latin-ext` | `https://fonts.gstatic.com/s/jetbrainsmono/v24/tDbv2o-flEEny0FZhsfKu5WU4zr3E_BX0PnT8RD8yKwBNntkaToggR7BYRbKPx7cwgknk-6nFg.woff2` |
| `jetbrains-mono-latin.woff2` | 31340 bytes, SHA-256 `2c32b9b3ee358c119e210f6f5195f9bd34894d78a785ff2e95d60e718e400af4` |
| `jetbrains-mono-latin-ext.woff2` | 11596 bytes, SHA-256 `9c38cb2d0d2d93c1ee6e21fa78db76f13ea7e15e15cc64214c7ca89b6aaa35c4` |
| Lizenz | SIL Open Font License 1.1, ohne Reserved Font Name |
| Lizenztext | `OFL-JetBrainsMono.txt`, `https://raw.githubusercontent.com/google/fonts/2e05c1cf00a6e4f40a4b931600a90881c26e15cd/ofl/jetbrainsmono/OFL.txt` (der letzte Commit von google/fonts, der die Datei berührt hat), 4399 bytes, SHA-256 `b2fe5e8987594e9ffd1d2ca52a2f5d73eb8335243893c5d6254b5ad69269591d`; liegt in `fonts/` von `holzcloud` |

### Updating

Der User-Agent ist nicht optional. Ohne einen Chrome-artigen liefert
`fonts.googleapis.com` ein Stylesheet mit TTF-Verweisen statt woff2, und die
Dateien wären dreimal so gross.

```bash
UA='Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36'
T=cmd/holzcloud/templates/public/holzcloud/fonts
W=cmd/holzcloud/templates/public/weide/fonts   # zweiter Ort, nur Manrope
R=cmd/holzcloud/templates/public/rudel/fonts   # dritter Ort, nur Manrope

# 1. Das Stylesheet holen. Es enthält einen @font-face je Teilmenge; gebraucht
#    werden genau die beiden Kommentare /* latin */ und /* latin-ext */.
curl -sS -A "$UA" 'https://fonts.googleapis.com/css2?family=Manrope:wght@200..800&display=swap'      > manrope.css
curl -sS -A "$UA" 'https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400..500&display=swap' > jbmono.css

# 2. Die beiden URLs je Familie herausziehen und laden.
#    grep -A liefert den Block nach dem Kommentar der Teilmenge.
grep -A6 '/\* latin \*/'     manrope.css | grep -o 'https://[^)]*\.woff2'   # -> $T/manrope-latin.woff2
grep -A6 '/\* latin-ext \*/' manrope.css | grep -o 'https://[^)]*\.woff2'   # -> $T/manrope-latin-ext.woff2
grep -A6 '/\* latin \*/'     jbmono.css  | grep -o 'https://[^)]*\.woff2'   # -> $T/jetbrains-mono-latin.woff2
grep -A6 '/\* latin-ext \*/' jbmono.css  | grep -o 'https://[^)]*\.woff2'   # -> $T/jetbrains-mono-latin-ext.woff2

# 3. Manrope an den zweiten und dritten Ort kopieren. Wer das vergisst, lässt
#    die Vorlage `weide` oder `rudel` auf der alten Fassung stehen — sie
#    rendert weiter und fällt nirgends auf, bis jemand zwei der Seiten
#    nebeneinander sieht.
cp "$T"/manrope-latin.woff2 "$T"/manrope-latin-ext.woff2 "$W"/
cp "$T"/manrope-latin.woff2 "$T"/manrope-latin-ext.woff2 "$R"/
cmp "$T"/manrope-latin.woff2     "$W"/manrope-latin.woff2
cmp "$T"/manrope-latin-ext.woff2 "$W"/manrope-latin-ext.woff2
cmp "$T"/manrope-latin.woff2     "$R"/manrope-latin.woff2
cmp "$T"/manrope-latin-ext.woff2 "$R"/manrope-latin-ext.woff2

# 4. Grösse und Prüfsumme in dieses Verzeichnis übertragen, und die
#    unicode-range aus dem Stylesheet in die @font-face-Blöcke von
#    templates/public/holzcloud/style.css, templates/public/weide/style.css UND
#    templates/public/rudel/style.css.
( cd "$T" && wc -c *.woff2 && shasum -a 256 *.woff2 )

# 5. Den Lizenztext der Familie holen, ebenfalls von google/fonts, und neben
#    jede Kopie der Schrift legen. Die Commit-Hashes unten sind die in den
#    Tabellen oben; bei einer neuen Fassung den letzten Commit nehmen, der die
#    Datei berührt hat (`git log -1 -- ofl/manrope/OFL.txt` in google/fonts), und
#    Grösse und Prüfsumme in den Tabellen nachführen.
curl -sSfL -o OFL-Manrope.txt        'https://raw.githubusercontent.com/google/fonts/16c2976c68c3137c09c69c8e9d3deada699d157e/ofl/manrope/OFL.txt'
curl -sSfL -o OFL-JetBrainsMono.txt  'https://raw.githubusercontent.com/google/fonts/2e05c1cf00a6e4f40a4b931600a90881c26e15cd/ofl/jetbrainsmono/OFL.txt'
shasum -a 256 OFL-Manrope.txt OFL-JetBrainsMono.txt   # gegen die Tabellen
cp OFL-Manrope.txt "$T"/ && cp OFL-Manrope.txt "$W"/ && cp OFL-Manrope.txt "$R"/
cp OFL-JetBrainsMono.txt "$T"/
cmp "$T"/OFL-Manrope.txt "$W"/OFL-Manrope.txt
cmp "$T"/OFL-Manrope.txt "$R"/OFL-Manrope.txt
go run ./tools/licenses        # die Hinweise tragen jeden Lizenztext mit
```

Danach die beiden Tabellen oben nachführen und `go test ./...` laufen lassen.

## Lizenzen der Fremdbestandteile

**htmx** steht unter 0BSD (Zero-Clause BSD) und verlangt nichts, auch keinen
Hinweis. Der Text liegt trotzdem als `htmx.LICENSE` neben `htmx.min.js` und geht
in die Hinweise des Programms ein, damit er nicht erst gesucht werden muss.

**Manrope und JetBrains Mono** stehen unter der SIL Open Font License 1.1, ohne
Reserved Font Name. Sie ist mit der AGPL, unter der holzcloud-CMS steht,
verträglich: sie bindet nur die Schriftdateien selbst. Sie verlangt aber den
Urheberrechtsvermerk und den Lizenztext bei jeder Kopie der Schrift und verbietet,
die Schriften einzeln zu verkaufen. Weil eine Vorlage als Archiv für sich
unterwegs ist, trägt jede Vorlage den Text in ihrem eigenen `fonts/`-Verzeichnis:
`OFL-Manrope.txt` in `holzcloud`, `weide` und `rudel`, `OFL-JetBrainsMono.txt` in
`holzcloud`. Damit ein Archiv so eine Datei überhaupt aufnimmt, erlaubt der
Upload `.txt` (TEMPLATE-SPEC §2.4); `/t/` liefert sie als `text/plain` aus.
`internal/tmplmgr/licence_test.go` hält fest, dass jede ausgelieferte Schrift
ihren Text neben sich hat und ihn durch ein Archiv behält.

**Die Go-Module und die Go-Laufzeit** stehen unter MIT, BSD-3-Clause (die
`golang.org/x/*`-Module und Go selbst, mit `PATENTS`) und Apache-2.0 (wazero, mit
seiner `NOTICE`). Alle verlangen ihren Text bei der Weitergabe eines Programms
in Binärform, Apache-2.0 zusätzlich den Inhalt der `NOTICE`. Diese Texte müssen
also mit ausgeliefert werden, und sie werden es: das Programm trägt
`internal/licenses/THIRD-PARTY-NOTICES.txt`, unverändert zusammengestellt von
`go run ./tools/licenses` aus dem Wurzelverzeichnis jedes gelinkten Moduls, aus
`GOROOT`, aus `htmx.LICENSE` und aus den OFL-Texten. `go run ./tools/licenses
-check` läuft in der CI und vor jedem Release, und
`cmd/holzcloud/licenses_test.go` schlägt fehl, wenn ein Modul der Build-Info in
den Hinweisen fehlt. `holzcloud licenses` gibt sie aus, Einstellungen → Über
verlinkt sie, und jedes Release trägt sie als `THIRD-PARTY-NOTICES.txt` mit.

**Die Plugin-Zips** tragen ihren eigenen Text: `plugin.wasm` ist übersetztes Go
und enthält die Go-Laufzeit. Jedes Archiv hat deshalb einen Eintrag `LICENSE`
an der Wurzel, den `go run ./tools/wasm` schreibt: `LICENSE` und `PATENTS` aus
dem `GOROOT` der festgelegten Toolchain, beim Bauen unverändert kopiert, dazu
die `LICENSE` dieses Repositorys (AGPL-3.0) für den Quelltext des Plugins und
das SDK. `go run ./tools/wasm -check` vergleicht jedes Archiv Byte für Byte,
also auch diesen Eintrag, und `tools/wasm/licence_test.go` hält fest, dass jede
ausgelieferte Zip die Go-Texte wortgleich enthält. Beim Installieren legt der
Host die Datei neben das Modul; ausgeliefert wird sie nie.

## Das Basis-Image

Das Container-Image baut auf

`gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5`

(linux/amd64) und gibt damit weiter, was darin liegt. Geprüft am 2027-01-01 an
zwei unabhängigen Quellen: Quelle 1 ist das Image am gepinnten Digest selbst
(`docker create` und `docker export`, nichts daraus ausgeführt), Quelle 2 das
Debian-Quellpaket. Die Prüfsumme ist jeweils auf beiden Seiten dieselbe, die
Dateien sind also Byte für Byte gleich.

| Paket | Version | Lizenz laut `copyright` | SHA-256 der `copyright`-Datei (Image = Debian) | Quelle 2 |
|---|---|---|---|---|
| base-files | 13.8+deb13u8 | GPL-2+; für die Texte unter `common-licenses/` «verbatim» | `c84c664bce3a83eaa327bb9e354c0df588bc535b5e95474aab7ca3cce74937cd` | https://sources.debian.org/data/main/b/base-files/13.8+deb13u8/debian/copyright |
| ca-certificates | 20250419+deb13u1 | GPL-2+ und MPL-2.0 | `e85e1bcad3a915dc7e6f41412bc5bdeba275cadd817896ea0451f2140a93967c` | https://sources.debian.org/data/main/c/ca-certificates/20250419+deb13u1/debian/copyright |
| media-types | 13.0.0 | ad-hoc (`Copyright: public-domain`) | `5ded7c53199b6a1d089b0b7e231d77e5c84081c7156b372b3f11ad9c1c2c5cc7` | https://sources.debian.org/data/main/m/media-types/13.0.0/debian/copyright |
| netbase | 6.5 | GPL-2 | `795b66147ea5ad692991caa7008ece551fb0fa88b9c53656223bd1518dc58ab2` | https://sources.debian.org/data/main/n/netbase/6.5/debian/copyright |
| tzdata | 2026f-0+deb13u1 | public-domain | `cb61132bc0fc7b26ef5a82ee18b2fb644a1362f4f286ed980ff22e408471f59a` | https://sources.debian.org/data/main/t/tzdata/2026f-0+deb13u1/debian/copyright |
| tzdata-legacy | 2026f-0+deb13u1 (Quellpaket tzdata) | public-domain | `cb61132bc0fc7b26ef5a82ee18b2fb644a1362f4f286ed980ff22e408471f59a` | wie tzdata |

Die Lizenztexte, auf die diese Dateien verweisen, ebenfalls an beiden Quellen
gleich (Quelle 2: `https://sources.debian.org/data/main/b/base-files/13.8+deb13u8/licenses/<name>`):

| Text | SHA-256 (Image = Debian) | gebraucht von |
|---|---|---|
| GPL-2 | `edaef632cbb643e4e7a221717a6c441a4c1a7c918e6e4d56debc3d8739b233f6` | base-files, ca-certificates, netbase |
| MPL-2.0 | `fab3dd6bdab226f1c08630b1dd917e11fcb4ec5e1e020e2c16f83a0a13863e85` | ca-certificates (im `copyright` selbst genannt) |

Unter `/usr/share/common-licenses/` liegen darüber hinaus die übrigen Texte, die
Debian 13 mit base-files ausliefert (AGPL, GFDL, LGPL, Apache, Artistic, BSD,
BSL, CC, MPL-1.1, OFL). Auch sie stimmen Byte für Byte mit dem Quellpaket
überein.

**distroless** (https://github.com/GoogleContainerTools/distroless) steht unter
Apache-2.0, geprüft an der `LICENSE` des Repositorys (SHA-256
`cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30`)
und an den Angaben der GitHub-API (`gh api repos/GoogleContainerTools/distroless`).
Zu den Dateien, die kein Debian-Paket so mitbringt: `etc/nsswitch.conf` ist Byte
für Byte `static/nsswitch.conf` aus dem distroless-Repository (SHA-256
`e241e67d7b5c15a5ace818d89277507b5ded8b49688b7a4431afb3b1041a3759`), steht also
unter dessen Apache-2.0; das Repository führt keine `NOTICE`-Datei, und der
Apache-2.0-Text liegt im Image unter `/usr/share/common-licenses/Apache-2.0`.
`etc/passwd`, `etc/group`, `usr/lib/os-release` (weicht von base-files ab und
nennt distroless) und das Zertifikatsbündel `etc/ssl/certs/ca-certificates.crt`
sind erzeugte Dateien. Urteil: von distroless stammen Konfigurationszeilen, kein
Programmcode.
Was sonst in keiner `var/lib/dpkg/status.d/*.md5sums` steht, sind symbolische
Verweise (vor allem unter `usr/share/zoneinfo`), die Paketdatenbank selbst, die
Dateien, die `docker create` anlegt, und Konfigurationsdateien unter `etc/`, die
ihrem Namen nach zu netbase, media-types und base-files gehören. Debian führt
solche conffiles nicht in `md5sums`, und diese Zuordnung wurde nicht gegen die
`.deb`-Pakete geprüft.

**Kein ausführbares Programm.** Keine Datei im Image beginnt mit der ELF-Magie.
Urteil: die GPL-Anteile liegen nur als Daten- oder Quellform vor, die Pflichten
der GPL für Objektcode entstehen nicht.

**Die Texte reisen schon mit.** Das Image trägt `/usr/share/doc/<paket>/copyright`
für alle sechs Pakete und die Texte unter `/usr/share/common-licenses/`. Ein
zusätzliches `COPY` ist nicht nötig.

### Nachführen

Schlägt Dependabot einen neuen Digest vor, dieselbe Prüfung an beiden Quellen
wiederholen und Tabelle und Digest in derselben Änderung nachführen, so wie bei
Go-Modulen `tools/licenses` mitläuft. `cmd/holzcloud/dockerfile_test.go` wird
rot, solange der Digest der Laufzeit-Stufe nicht in diesem Abschnitt steht.
