# Changelog

This file records what changed between two versions for somebody who runs this
software. It follows the shape of
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) — newest release at the
top, one heading per version with a number and a date, groups below it.
Whoever writes the next entry, please join in.

Under a version heading the entry is cut into groups with a third-level
heading: `### Neu` for what is new, `### Verbessert` for what works better,
`### Behoben` for what was broken and is not any more, and `### Gut zu wissen`
for what an operator has to do or watch out for. The screen shows them in that
order, new things first, whatever order the file has them in.

Keep new entries short: one sentence per change, a handful per group, no
history of how it was found. The reasons belong in the commit and in docs/.
Entries from before this rule are longer and are shown whole.

The numbers are the same as the tags in the repository. The repository was set
up anew with 0.1.6, which is its first tag and its first release; the entries
from 0.0.1 to 0.1.5, and those below them with the numbers of an earlier count
(1.4 to 2.9.1), stay here because they are still the history of this code.

## 0.1.15 — 2027-01-01

### Behoben

- Wurde das Kontaktformular-Plugin einer älteren Installation aktualisiert, meldete die Verwaltung eine geänderte Migration, und die neue Fassung lief erst nach einem Neustart.

### Gut zu wissen

- Wer die Meldung schon sieht, lädt das Plugin nach dem Update einmal neu hoch.

## 0.1.14 — 2027-01-01

Ein Sicherheits-Release. Bitte bald einspielen.

### Verbessert

- Ein gestohlener oder erratener Zugang hat weniger Spielraum: Sitzungen liegen nur noch gehasht in der Datenbank, und die erste Einrichtung des zweiten Faktors fragt nach dem Passwort.
- Bei der Anmeldung über OpenID Connect merkt sich das CMS beim ersten Mal die feste Kennung des Anbieters und verlangt sie danach.
- KI-Schlüssel sehen Kundendaten in Bestellungen nur noch mit einem eigenen Recht.
- Wird ein altes Erneuerungs-Token eines KI-Zugangs nochmals benutzt, ist die ganze Verbindung gesperrt; neue Registrierungen sind begrenzt.
- Stornierte und nicht bezahlte Online-Bestellungen geben ihre Ware an den Lagerbestand zurück; unbezahlte verfallen von selbst.
- Die Empfangsbestätigung des Kontaktformulars ist ein fester Text und je Empfänger und Netz begrenzt.
- Go 1.27.5, und das Container-Image steht auf Debian 13.

### Behoben

- Ohne Anmeldung konnten grosse Uploads an die Verwaltung Platte und Speicher füllen.
- Eine präparierte Video-Datei konnte den Server in eine Endlosschleife schicken.
- Viele Fehlversuche von vielen Adressen konnten die Anmeldung für alle sperren.
- Eine beendete Sitzung blieb unter Umständen bestehen, auch nach `holzcloud user passwd`.
- Einmal-Links und der Payrexx-Schlüssel erscheinen nicht mehr im Protokoll.
- Bilder und Videos behalten auch beim Website-Import keine Kamera- und Ortsdaten mehr.
- Der CSV-Export des Kontaktformulars kann in Excel keine Formeln mehr ausführen.
- Ein Theme kann über `safeHTML` keine Skripte oder Weiterleitungen mehr einschleusen.
- Zusammengestellte Kontaktformulare mit Einwilligungstext liessen sich nicht absenden.
- Weitere kleinere Lücken bei Warenkorb, Passwort-Links, Import-Grenzen und Dateirechten.

### Gut zu wissen

- Nach dem Update melden sich alle neu an.
- Das neue `kontaktformular.zip` (1.6.1) muss einmal hochgeladen werden, sonst fehlen die Korrekturen am Formular.
- Bestellungen von vor dem Update verfallen nicht und buchen beim Stornieren nichts zurück; offene bitte von Hand prüfen.
- Wer Kundendaten per KI braucht, stellt einen neuen Schlüssel mit diesem Recht aus.
- Nach dem Update sollten Administratoren sich einmal per OpenID Connect anmelden. Vor einem Anbieterwechsel hilft `holzcloud user sso -reset-subject`.
- Konten, die nur per Single Sign-on angelegt wurden, brauchen für den zweiten Faktor ein Passwort (`holzcloud user passwd`).
- Ein Website-Import darf bis 1 GB gross sein; die übrigen Formulare der Verwaltung ohne Anmeldung höchstens 1 MB.
- Ausserhalb der mitgelieferten systemd-Unit bitte einmal `chmod 700` auf das Datenverzeichnis setzen und die neue Backup-Unit übernehmen.
- Ein Zurück auf 0.1.13 braucht den Snapshot, den der Dienst vor dem Update schreibt (Migrationen 00072 bis 00076).

## 0.1.13 — 2026-12-18

### Neu

- Mit `HOLZCLOUD_ADMIN_HOST` antworten Verwaltung, Anmeldung, OAuth, KI-Zugang und Upload-Links nur noch auf dieser einen Adresse; auf jeder anderen gibt es ein schlichtes 404.
- Solange die Variable fehlt, zeigt die Übersicht Administratoren einen Hinweis mit der passenden Zeile.
- Mit `HOLZCLOUD_SECURE=true` sendet die Anwendung selbst HSTS (eine Woche, `HOLZCLOUD_HSTS_MAX_AGE` in Sekunden, 0 schaltet es ab).

### Verbessert

- Ein Netz kann höchstens zehn Bestellungen pro Stunde aufgeben; eine fehlgeschlagene Bestellung zählt nicht.
- Eine E-Mail-Adresse erhält höchstens drei Bestellbestätigungen am Tag, und jede Website hat eine Obergrenze pro Stunde; eine Bestellung darüber wird mit der Bitte abgewiesen, es später noch einmal zu versuchen.
- Die Bestellbestätigung sagt, was zu tun ist, wenn man nicht selbst bestellt hat: nichts bezahlen und auf die E-Mail antworten.
- Die Bestellbestätigung nennt weder Name noch Adresse noch Bemerkung; die Meldung an den Shop enthält weiterhin alles.
- Die drei Bestätigungen am Tag zählen je Postfach, auch bei anderer Grossschreibung oder mit «+Zusatz»; Adressen mit unsichtbaren Zeichen werden abgewiesen.
- Einzeilige Felder der Kasse nehmen keine Zeilenumbrüche und Steuerzeichen mehr an.
- Eine Bestellung wird nur noch von der Kassenseite selbst angenommen, und das Bestellformular ist in der Grösse und je Feld in der Länge begrenzt.
- Anfragen ohne Warenkorb legen höchstens 30 neue Warenkörbe pro Netz und 1000 pro Website und Stunde an.
- Die mitgelieferten Vorlagen siezen Besucher jetzt auch auf Spanisch («usted») und Italienisch («Lei»).
- Die Prüfung beim Hochladen eines Templates lehnt weitere Wege ab, Fremdes zu laden: mehrwertiges `rel`, `image-set`, getarnte Adressen, `<meta refresh>`, `<base href>` und ein Skript mit Namensraum-Präfix in einer SVG.

### Behoben

- Wird eine Bestellung zweimal abgeschickt (Doppelklick), entsteht nur noch eine Bestellung; der zweite Klick zeigt den leeren Warenkorb.
- Warenkörbe, die 30 Tage niemand angerührt hat, werden gelöscht.
- Ein ausverkaufter Artikel legt keinen leeren Warenkorb mehr an.
- Die Kasse nimmt keine E-Mail-Adresse mit mehr als 254 Zeichen mehr an.
- Die Meldung zu einem ausverkauften Artikel an der Kasse erscheint in der Sprache der Seite und nicht mehr immer auf Deutsch.
- Zwei Einrichtungen im selben Moment erzeugen nicht mehr zwei Administratoren.
- Eine auf eine Website beschränkte Redaktion sieht unter Vorlagen nur die eigenen Websites.
- Gelöschte Daten werden in der Datenbankdatei überschrieben.
- Links aus der Verwaltung zu einer Website (Ansehen, Tags, Versandmail, Vorschau-Link, Bestell-Plugin) führen zur Domain der Website statt zur Adresse der Verwaltung.
- Die Suche findet und zeigt nur noch Text, der auf der Seite sichtbar steht, keine Kommentare, Skripte oder Attributwerte mehr.
- Die Suche in einer weiteren Sprache (zum Beispiel `/fr/suche`) listet nur Seiten dieser Sprache und verlinkt sie mit dem Sprachpräfix.
- Ein zugeschnittenes WebP-Bild wird als das gespeichert und ausgeliefert, was es ist (PNG).
- Eigene Texte, die ein Theme über `th` ausgibt, werden wie Seiteninhalt bereinigt.
- Menüeinträge zeigen nur noch Seiten der eigenen Website; ein Eintrag auf eine Seite einer anderen Website erscheint als Text ohne Link.

### Gut zu wissen

- Die neue Variable `HOLZCLOUD_ORDER_MAILS_PER_HOUR` (Standard 60) legt fest, wie viele Bestellbestätigungen eine Website pro Stunde verschickt.
- Die Kasse setzt das neue Cookie `hc_kasse` (zwei Stunden); in einem Shop die Datenschutzseite neu erzeugen oder ihre Cookie-Tabelle ergänzen.
- Eine eigene Vorlage übersetzt die Meldung zu einem ausverkauften Artikel mit dem Schlüssel `%s is no longer available in the quantity needed. Please adjust your cart.` in `lang/<tag>.json`; fehlt er, erscheint sie englisch.
- Ohne `HOLZCLOUD_ADMIN_HOST` ändert sich nichts; der Start warnt einmal im Log. Mit OpenID Connect muss der Wert der Host von `HOLZCLOUD_OIDC_REDIRECT_URL` sein, sonst startet der Dienst nicht.
- Das Beispiel-Caddyfile setzt HSTS nicht mehr; eine vorhandene Caddyfile mit dieser Zeile überschreibt weiter den Wert der Anwendung.
- `holzcloud compact` räumt auch älteren freien Platz und den Suchindex auf.
- Nach dem Wechsel auf eine eigene Verwaltungsadresse neu anmelden und die Adresse in KI-Assistenten ändern; der Weg zurück: Variable entfernen und neu starten (deploy/DEPLOY.md, «Admin host»).
- Ein Zurück auf 0.1.12 braucht den Snapshot, den der Dienst vor dem Update schreibt, weil 0.1.13 eine Datenbank-Migration (00071) mitbringt (deploy/DEPLOY.md, «Rolling back»).
- Nach dem Update werden ältere Seiten im Hintergrund neu für die Suche erfasst (Sekunden bis wenige Minuten); die Suche funktioniert in der Zwischenzeit.
- Die Datenbank wächst einmalig um etwa die Grösse der Seitentexte; `holzcloud compact` bei gestopptem Dienst gibt den Platz zurück.
- Ein Template oder eine SVG, die die neue Prüfung nicht besteht, wird beim nächsten Hochladen abgelehnt, die Meldung nennt die Datei; installierte Templates laufen weiter.
- In einem Theme trägt `.Search.Results[].URL` jetzt das Sprachpräfix, und in einem eigenen Template entfernt `th` `class` und `style` aus dem Satz; das Suche-Plugin muss nicht neu hochgeladen werden.
- Bereits zugeschnittene Bilder korrigiert der Medienlauf beim Start von selbst.
- Freischaltungen geschützter Seiten bleiben bei einem Update von 0.1.12 bestehen; wer von 0.1.5 oder älter kommt, dessen Freischaltungen enden einmal (seit 0.1.6).

## 0.1.12 — 2026-12-16

### Behoben

- Bekannte Sicherheitslücken in der Go-Standardbibliothek und in `golang.org/x/net` sind geschlossen (Go 1.26.12, `x/net` 0.64.0, `x/crypto` 0.60.0).

### Gut zu wissen

- Bitte bald aktualisieren; an der Bedienung ändert sich nichts.

## 0.1.11 — 2026-12-11

### Behoben

- Die Vorschau im Editor zeigt Snippets so wie die öffentliche Seite, auch dort, wo das Theme sie selbst ausgibt, statt `[[snippet:…]]` stehen zu lassen.

## 0.1.10 — 2026-12-11

### Behoben

- Frühere Fassungen einer Seite halten jetzt auch die eigenen Felder und Gruppen fest, und «Wiederherstellen» bringt sie zurück.
- Ein Speichern, das nur Felder ändert, legt eine Fassung an.

### Gut zu wissen

- Fassungen von vor 0.1.10 enthalten keine Felder; beim Wiederherstellen bleiben die heutigen Felder stehen.

## 0.1.9 — 2026-12-11

### Behoben

- Ändert ein Assistent eine Seite eines eigenen Seitentyps, bleiben ihre Felder und Gruppen erhalten; bisher wurden sie beim Speichern verworfen.

## 0.1.8 — 2026-12-05

### Neu

- `NOTICE` und `TRADEMARKS.md` nennen den Urheber, die Zusatzbedingungen und die Regeln für Name und Zeichen.
- Das Image trägt `LICENSE`, `NOTICE` und die Markenlizenz; das Release hängt sie an.
- Die Plugin-Zips hängen am Release.

### Gut zu wissen

- Name und Zeichen stehen ab 0.1.8 unter einer eigenen Lizenz, nicht unter der AGPL.
- Das Theme `holzcloud` zeigt das Familienzeichen nicht mehr; ohne eigenes Logo steht dort der Name der Website.
- Das Theme `holzcloud` färbt Seiten nicht mehr nach ihrer Adresse.
- Beiträge brauchen eine `Signed-off-by`-Zeile.

## 0.1.7 — 2026-12-04

### Neu

- Jeder Release trägt eine signierte Herkunftsangabe für Binär und Image und eine Software-Stückliste (`holzcloud-linux-amd64.spdx.json`); wie man beides prüft, steht in `SECURITY.md`.

### Verbessert

- Aktualisierte Abhängigkeiten: SQLite-Treiber 1.64.0 und goose 3.30.2.

### Behoben

- `docker run -v holzcloud:/data …` startet wieder: Das Image bringt ein Datenverzeichnis mit, das dem Dienstnutzer gehört, statt an einer Datenbank zu scheitern, die es nicht anlegen darf.

### Gut zu wissen

- Fragen und Ideen haben jetzt ein Forum: die Discussions des Repositorys.

## 0.1.6 — 2026-12-04

### Neu

- `holzcloud licenses` gibt die Lizenztexte aller Fremdbestandteile aus, „Über“ verlinkt sie, und jedes Release führt sie als `THIRD-PARTY-NOTICES.txt` mit; die Plugin-Zips tragen eine `LICENSE`-Datei mit der Lizenz der Go-Laufzeit.
- Ein Plugin, das dreimal hintereinander scheitert, pausiert 30 Sekunden; seine Seiten antworten dann mit 503 und `Retry-After`, und die Fehlerzeile im Admin nennt, bis wann.
- Öffentliche Formulare begrenzen Absendungen mit Dateien (vier gleichzeitig, aus einem Netz zwei gleichzeitig und 30 pro Stunde) und bitten darüber in der Sprache der Seite, es später erneut zu versuchen; Nachrichten ohne Datei bleiben unberührt.

### Verbessert

- Das Passwortformular einer geschützten Seite sperrt nach zehn Fehlversuchen je Besucher für 15 Minuten, und `HOLZCLOUD_ARGON2_CONCURRENCY` begrenzt, wie viele Passwortprüfungen gleichzeitig laufen.
- Ein neues Passwort für eine geschützte Seite beendet alle früheren Freischaltungen, und geschützte Seiten lassen sich in jeder Sprache freischalten.
- Plugins liefern keine Skripte mehr aus, und eine Plugin-Migration darf nur noch ihre eigenen Tabellen schreiben und höchstens zehn Sekunden laufen.
- Eine Absendung darf höchstens ein Video enthalten (rund 74 statt 192 MB insgesamt), und Anhänge belasten den Arbeitsspeicher kaum noch.
- Eine Weiterleitung auf einen fremden Server wird abgelehnt, und die Vorlagen holzcloud, weide und rudel tragen die SIL Open Font License neben ihren Schriften.

### Behoben

- Ein Besucher, der die Seite schliesst, während ein Plugin arbeitet, schaltet es nicht mehr ab, und ein Plugin startet nach Zeitüberschreitung oder Absturz von selbst wieder.
- Ein animiertes GIF mit sehr vielen Bildern braucht beim Hochladen nicht mehr grosse Mengen Arbeitsspeicher.
- Erfundene Anmeldeadressen verschaffen einem angegriffenen Konto kein neues Kontingent mehr, und drei falsche Codes beenden eine Anmeldung auch, wenn sie gleichzeitig kommen.

### Gut zu wissen

- Hinter einem Reverse-Proxy, der nicht in `HOLZCLOUD_TRUSTED_PROXIES` steht, sehen alle Besucher wie eine Adresse aus: Zehn falsche Anmeldungen sperren dann alle aus, bis ein Neustart die Sperren aufhebt.
- Formulare nehmen keine SVG-Dateien von Besuchern an; ist der freie Platz knapp (`HOLZCLOUD_MIN_FREE_BYTES`), kommt die Nachricht ohne Datei an.
- Der Ordner `.upload-spool` im Datenverzeichnis gehört nicht zur Sicherung.
- Das Repository ist neu aufgesetzt: 0.1.6 ist der erste Release, ältere Releases und Image-Versionen gibt es nicht mehr; wer eine ältere Fassung betreibt, aktualisiert direkt auf 0.1.6.

## 0.1.5 — 2026-11-24

### Neu

- Ein Wert wie eine Versions- oder Telefonnummer steht je Website einmal auf der neuen Seite „Werte“ und erscheint überall, wo `[[wert:kennung]]` im Text oder in einer Link-Adresse steht; über MCP lässt er sich lesen und setzen.
- Je Website lassen sich die Rechtsrahmen EU, Schweiz, Vereinigtes Königreich und USA wählen; daraus entstehen Entwürfe für Datenschutzerklärung und Impressum auf Deutsch, Englisch, Französisch, Italienisch und Rätoromanisch.
- Eine Website mit dem Rechtsrahmen USA beachtet das Signal Global Privacy Control und bietet die Seite „Do Not Sell or Share“ mit einem Widerspruchsformular.
- Die Liste „Bereit für den Start?“ nennt, was vor dem Start einer Website noch offen ist.
- Die Daten einer Person lassen sich finden, herausgeben, berichtigen und löschen, auch in Plugins mit Datenschutz-Schnittstelle, und Besucher stellen ihre Anfrage über ein öffentliches Formular.
- Je Website gelten Aufbewahrungsfristen, nach denen der Server abgelaufene Personendaten einmal am Tag selbst löscht, und daraus entsteht ein Verzeichnis der Verarbeitungstätigkeiten.

### Verbessert

- Wer nicht veröffentlichen darf, kann Menüs, Textbausteine, Alben, Schlagwörter, Weiterleitungen, verwendete Dateien, Einstellungen, Design und Wortlaut der Website und veröffentlichte Produkte öffnen, aber nicht mehr ändern; ein Plugin sagt mit `respects_read_only`, dass es das ebenso hält.
- Jede Sicherung enthält eine Datei `SHA256SUMS`, und die Wiederherstellung lehnt eine beschädigte Sicherung ab und nennt Mediendateien, die ihr fehlen.
- `holzcloud check -files DIR` nennt jede Mediendatei, die in DIR fehlt.
- `backup.sh` meldet es, wenn das Aufräumen eine alte Sicherung nicht entfernen kann.
- Ein Programm ab 0.1.5 startet nicht gegen eine Datenbank, die ein neueres schon migriert hat, und ein Neustart nach einer fehlgeschlagenen Migration behält die Sicherung von vor dem Update, statt die halb migrierte Datenbank zu sichern.
- Die Vorlagen-Spezifikation ist jetzt der Template-Vertrag 1.0: `holzcloud template check` nennt ihn, und ein Theme kann in `theme.json` angeben, für welchen Vertrag es geschrieben ist.

### Behoben

- Der Medienfilter „Unbenutzt“ urteilt nach derselben Regel wie die Anzeige „Verwendet“.
- Ein Plugin lädt fertig, auch wenn die Anfrage abbricht, die es eingeschaltet hat.

### Gut zu wissen

- Das Update führt die Migrationen 62 bis 69 aus; vorher eine Sicherung machen, wie [deploy/DEPLOY.md](https://github.com/holzcloud/holzcloud-cms/blob/main/deploy/DEPLOY.md) es beschreibt.
- Bestehende Websites folgen danach den Rechtsrahmen EU und Schweiz; wer andere braucht, wählt sie in den Einstellungen der Website.
- Programme vor 0.1.5 kennen diese Weigerung nicht: Wer nach dem Update auf 0.1.4 zurückgeht, setzt dazu die Datenbank von vor dem Update wieder ein, wie *Rolling back* in deploy/DEPLOY.md es beschreibt.
- Bricht die Anfrage genau beim Einschalten eines Plugins ab, kann es in seltenen Fällen eingeschaltet, aber nicht geladen bleiben; dann das Plugin aus- und wieder einschalten oder den Dienst neu starten.

## 0.1.4 — 2026-11-12

### Verbessert

- Wer nicht veröffentlichen darf, kann eine veröffentlichte Seite nicht mehr ändern, umbenennen, verschieben oder löschen. Der Editor sagt das oben und nennt den Weg: Seite duplizieren und die Kopie zur Prüfung einreichen.
- Benutzer anlegen, Zugangslinks ausstellen, fremde Passwörter setzen, Sitzungen anderer beenden und einen bestätigten zweiten Faktor ersetzen fragen zuerst nach dem Passwort.
- Eine Menü-Adresse wie `holzverband.example` bekommt `https://` vorangestellt. Adressen, die das Menü nicht verlinken kann, werden beim Speichern abgelehnt.
- Go 1.26.11 schliesst bekannte Lücken der Standardbibliothek; SQLite-Treiber, Markdown und Netzwerkbibliothek sind aktualisiert.

### Behoben

- Ein Bild aus der Mediathek einzufügen löscht nicht mehr die eigenen Felder der Seite. Seiten aus Blöcken lehnen das Einfügen ab.
- Ein Benutzer-Formular, das wegen einer vergebenen E-Mail-Adresse abgelehnt wird, ändert keine Rechte mehr.
- Ein neuer Menüeintrag wird geprüft wie ein bearbeiteter: keine Entwürfe, keine Seiten oder Einträge anderer Websites.
- Seitenschutz ohne Passwort oder mit zu kurzem Passwort speichert die Seite nicht mehr ungeschützt, sondern zeigt den Fehler am Passwortfeld.
- Sieben Löschknöpfe fragen wieder nach, bevor sie löschen. Beide Löschknöpfe passen in die Medienkarte.

### Gut zu wissen

- Ein Konto, das nur über Single Sign-on hereinkommt, kann die Passwort-Rückfrage nicht beantworten und damit auch keine Benutzer mehr anlegen oder ändern. Abhilfe: `holzcloud user passwd`.

## 0.1.3 — 2026-11-03

### Neu

- Die Neuerungen haben einen Reiter je Hauptversion; darunter stehen die Versionen als aufklappbare Karten, in jeder zuerst Neues, dann Verbessertes und Behobenes.
- Die Plugin-Seite zeigt eine Zeile je Plugin mit Status, Websites und Rechten. Ein Schalter und die Auswahl der Websites speichern sofort.

### Verbessert

- Im Benutzer-Formular wählt man nur noch die Websites aus. Die beiden Optionen „Ohne Häkchen“ sind entfallen.

### Gut zu wissen

- Ist bei einem Redakteur keine Website angekreuzt, darf er keine betreten. Ein bisher unbeschränkter Redakteur erscheint im Formular ohne Häkchen und verliert beim unveränderten Speichern den Zugriff. Vorher die gewünschten Websites ankreuzen.

## 0.1.2 — 2026-10-31

### Verbessert

- Der Eintrag des Kontaktformulars in der schmalen Leiste heißt jetzt „Nachrichten“ und bricht nicht mehr um (Plugin-Version 1.5.1).

### Behoben

- Der Bildschirm eines Plugins ließ in der Navigation den falschen Eintrag leuchten und klappte die Einstellungen auf. Jetzt leuchtet der Eintrag des Plugins selbst.

### Gut zu wissen

- Keine neue Migration, `backup.sh`, `restore.sh` und die Units sind unverändert gegenüber 0.1.1.

## 0.1.1 — 2026-10-26

### Neu

- Der Baustein „Bild und Text“ hat eine Lage für das Bild: links, rechts, oben oder unten. Bestehende Blöcke bleiben unverändert.

### Verbessert

- Die öffentliche Seite setzt kein Cookie, solange der Besucher nichts tut. Ein Test über alle acht Themes hält das fest.
- Sicherung per Timer, Nachholen verpasster Läufe, Aufräumen und die Kopie auf einen zweiten Rechner sind in einem Container durchgespielt. Die Belege stehen in [docs/beta.md](https://github.com/holzcloud/holzcloud-cms/blob/main/docs/beta.md).

### Gut zu wissen

- Schlüssel und `known_hosts` für die Kopie gehören nach `/opt/holzcloud/offsite-ssh`, nicht ins Home des Dienstbenutzers (siehe [deploy/DEPLOY.md](https://github.com/holzcloud/holzcloud-cms/blob/main/deploy/DEPLOY.md)).
- Die Kopie ist ein Spiegel: Was die Box verliert, verliert sie beim nächsten Lauf auch.
- Die Sicherung ist nicht atomar und das Aufräumen kann ein Verzeichnis bis zu einen Tag länger behalten.

## 0.1.0 — 2026-10-14

### Behoben

- `backup.sh` sicherte nur einen Teil. Jetzt gehören auch `plugins`, `sprachen` und `marke` dazu.
- `restore.sh` verweigert ein Verzeichnis ohne `MANIFEST` und setzt auf der Datenbank den Modus 600.
- Zehn Fehler in `deploy/DEPLOY.md` sind behoben, das Zurückrollen ist neu beschrieben.

### Verbessert

- Dienst, Aktualisieren, Zurückrollen, Sichern und Wiederherstellen sind unter echtem systemd durchgespielt. Das Programm selbst ist gegenüber 0.0.25 unverändert.

### Gut zu wissen

- Zum Aktualisieren von 0.0.25 das ganze Verzeichnis `deploy` nach `/opt/holzcloud/deploy` kopieren, `backup.sh` und `restore.sh` ausführbar machen und `rsync` installieren.
- Ein älteres Programm darf nicht gegen eine schon migrierte Datenbank gestartet werden.
- Was dieses Release zusagt und was nicht, steht in [docs/beta.md](https://github.com/holzcloud/holzcloud-cms/blob/main/docs/beta.md).

## 0.0.25 — 2026-10-11

Menüeinträge lassen sich bearbeiten, und die Eintragsliste ist auf dem Handy lesbar.

**Einträge bearbeiten statt löschen und neu anlegen.** Jeder Eintrag im Menüeditor
hat jetzt die Schaltfläche „Bearbeiten“. Auf der Seite dahinter ändert man Titel,
Art, Adresse, Seite und übergeordneten Eintrag. Ein Eintrag lässt sich nicht unter
sich selbst oder unter einen seiner eigenen Untereinträge schieben, und eine Seite
einer anderen Website wird abgewiesen. Schlägt eine Prüfung fehl, bleibt alles
unverändert.

**Die Änderung steht im Aktivitätsprotokoll.** Jede gespeicherte Änderung eines
Eintrags wird als `menu.item_update` festgehalten, mit dem Menü, dem Eintrag und
dem neuen Titel.

**Die Liste ist auf dem Handy lesbar.** Titel, Art und Adresse brechen jetzt in
ihrer eigenen Zeile um, statt sich mit den Schaltflächen zu überlagern. Auf
schmalen Bildschirmen stehen die Schaltflächen unter dem Text und sind groß genug
für den Daumen.

## 0.0.24 — 2026-10-11

Menüs haben einen eigenen Platz in der Leiste, und ihr Name lässt sich direkt in der Liste ändern.

**Menüs stehen im Hauptmenü.** In der schmalen Leiste links gibt es neben Seiten
und Medien jetzt einen eigenen Eintrag „Menüs“; unter den Einstellungen taucht er
nicht mehr auf. Menüs sind tägliche Arbeit am Inhalt, keine Einstellung. Die
Adressen bleiben dieselben, gespeicherte Lesezeichen funktionieren weiter.

**Der Name ist direkt in der Liste änderbar.** Jede Zeile der Menüliste hat ein
Feld mit dem Namen und die Schaltfläche „Umbenennen“, auch ohne JavaScript. Der
Schlüssel bleibt dabei unberührt, damit das Menü auf der Seite nicht verschwindet.
Wer den Schlüssel ändern will, tut das weiter im Menüeditor.

**Umbenennen steht im Aktivitätsprotokoll.** Anlegen, Ändern und Löschen eines
Menüs im Admin werden jetzt wie bei der KI-Schnittstelle unter `menu.create`,
`menu.update` und `menu.delete` festgehalten.

## 0.0.23 — 2026-10-10

Farben für die Programmseite holzWave, im Theme holzcloud.

**holzWave bekommt seine eigenen Farben.** Eine Seite mit dem Adressnamen
`holzwave` steht in Rosé auf dunklem Aubergine, wie das Programm selbst:
dunkel `#FF8FB8` auf `#14091A` (9,1 : 1), hell ein tieferes Rosé `#A82E5E` auf
`#FBEEF3` (5,8 : 1). Alle anderen Programmseiten bleiben unverändert.

## 0.0.22 — 2026-10-09

Vergleichstabellen auf dem Handy, im Theme holzcloud.

**Breite Tabellen schieben die Seite nicht mehr zur Seite.** Auf Telefonen bis
40em Breite scrollt eine Tabelle mit drei oder mehr Spalten in ihrem eigenen
Kasten; die erste Spalte bleibt dabei stehen, und ein Schatten am Rand zeigt,
dass es weitergeht. Tabellen mit zwei Spalten brechen um und bekommen eine
schmalere erste Spalte. Ebenso bricht ein langer Befehl im Lauftext jetzt um,
statt die Seite zu verbreitern. Tablet, Desktop und Druck bleiben unverändert.
Der Kasten lässt sich nicht mit der Tastatur scrollen, weil das ein `tabindex`
im Inhalt bräuchte, den ein Stylesheet nicht setzen kann.

## 0.0.21 — 2026-10-06

Sicherheitsprüfung, alle Gruppen. Eine Migration (00060) kommt mit, sie läuft
beim Start von selbst.

**Die Bestätigungsseite einer Bestellung ist nur noch über einen privaten Link
erreichbar.** Bisher lag sie unter `/bestellung/2026-0001`, und die Nummer zählt
hoch: Wer eine Nummer kannte, konnte alle anderen durchprobieren und Namen,
Adressen und Bestelltes lesen. Der Link enthält jetzt eine zufällige Kennung aus
32 Zeichen, die sich nicht erraten lässt. Die Bestellnummer steht weiter auf der
Seite und in den Mails, öffnet aber nichts mehr. Die Mails, die Weiterleitung
nach dem Absenden und die Rückkehr von der Zahlungsseite führen auf den neuen
Link. Ein alter Link mit der Nummer zeigt eine 404-Seite; schon verschickte
Bestätigungsmails sind davon betroffen, und wer sie noch einmal öffnen will,
bekommt den neuen Link vom Betreiber. Bestehende Bestellungen erhalten bei der
Migration ihre Kennung automatisch.

**Eine geschützte Startseite fragt jetzt nach dem Passwort.** Alle anderen Seiten
taten das schon, die Startseite lieferte ihren Inhalt an jeden aus. Nach der
Eingabe führt der Weg wieder auf die Startseite zurück, und der Inhalt wird wie
bei jeder geschützten Seite nicht von gemeinsamen Zwischenspeichern aufbewahrt.

**Das Passwort eines Versandkontos wandert nicht mehr mit zu einem anderen
Server.** Wer unter „Versand“ einer Website Server, Port oder Benutzernamen
ändert und das Passwortfeld leer lässt, bekommt jetzt die Meldung, das Passwort
erneut einzugeben, statt dass das gespeicherte Passwort an den neuen Server
geschickt wird. Bleiben alle drei gleich, bleibt das Passwort wie bisher
erhalten.

**Eine Zahlungsbestätigung kann eine abgeschlossene Bestellung nicht mehr
überschreiben.** Eine Bestellung wird nur noch als bezahlt oder fehlgeschlagen
vermerkt, solange sie offen ist oder ein früherer Versuch fehlgeschlagen war,
und nur, wenn die Zahlungsseite diejenige ist, die zu dieser Bestellung gehört.
Eine von Hand erfasste Rückerstattung bleibt also stehen.

**Unterschiedlich geschriebene Hostnamen belegen keinen Platz mehr im
Zwischenspeicher.** „Example.COM“, „example.com.“ und „example.com“ sind
dieselbe Adresse und werden einmal gespeichert, und der Speicher hat eine
Obergrenze.

**Unsinnig hohe Preise werden abgelehnt.** Ein Betrag über einer Milliarde ist
jetzt ein Fehler in der Eingabe, statt in einen kleinen oder negativen Betrag
umzuschlagen.

**Plugin-Migrationen dürfen nur noch eigene Tabellen anlegen.** Das SQL, das ein
Plugin mitbringt, lief bisher mit allen Rechten auf der ganzen Datenbank. Jetzt
darf es nur Tabellen und Indizes mit dem eigenen Präfix `plugin_<Kennung>_`
anlegen, ändern und löschen und in sie schreiben; in `plugin_store` darf es nur
schreiben, wenn es die eigene Kennung nennt. Lesen darf es Seiten, Websites,
Domains und die alten Formularnachrichten, mehr nicht. `ATTACH`, `PRAGMA`,
`VACUUM`, Trigger, Views und jede Berührung der Tabellen des Kerns werden
abgelehnt, bevor etwas ausgeführt wird, mit einer Meldung, die Migration und
Plugin nennt. Das mitgelieferte Kontaktformular ist davon nicht betroffen.

**Dateien aus einem Import und Plugin-Dateien werden nicht mehr als Seite
ausgeliefert.** Beim Import einer Website zählt, was in der Datei steckt, nicht
was das Archiv behauptet: Es gelten dieselben Typen wie beim Hochladen im
Admin (Bilder, PDF, Video). HTML, Skripte und XML unter einem Bildnamen werden
mit einem Hinweis im Bericht übersprungen, ebenso ein SVG, das etwas von einem
anderen Server lädt; gespeichert wird der erkannte Typ. Dateien, die ein Plugin
unter `/plugin-assets/` mitbringt, kommen mit `nosniff` und einer
Sandbox-Richtlinie heraus, und `.html`, `.svg` und `.xml` werden zum Herunterladen
angeboten statt im Browser geöffnet. Skripte und Stylesheets bleiben für die
Bildschirme des Plugins nutzbar.

**Bei weiteren heiklen Aktionen wird das Passwort erneut verlangt.** Wie schon
beim Löschen gilt das jetzt auch für: Zwei-Faktor ausschalten, neue
Wiederherstellungscodes, Plugin hochladen, Plugin einschalten, Vorlage
hochladen, Benutzer ändern (etwa die Rolle) und Website importieren. Ist die
Bestätigung älter als 15 Minuten, führt der Knopf zur Bestätigungsseite und von
dort zurück; hochgeladene Dateien müssen danach noch einmal ausgewählt werden.
Konten, die nur über Single Sign-on angelegt wurden und nie ein Passwort
bekommen haben, kommen an diesen Stellen wie beim Löschen nicht weiter, bis
der Betreiber mit `holzcloud user passwd` eines setzt.

**Ein hängender Mailserver blockiert den Postausgang nicht mehr.** Bisher galt
die Wartezeit nur für den Verbindungsaufbau; ein Server, der die Verbindung
annahm und dann schwieg, hielt den Versand beliebig lange fest. Jetzt hat die
ganze Sitzung (Begrüßung, Verschlüsselung, Anmeldung, Nachricht) eine
gemeinsame Frist von dem Dreifachen der eingestellten Wartezeit.

**SECURITY.md beschreibt die Zahlung richtig.** Dort stand, das Programm kenne
keine Zahlung. Das stimmt seit dem Laden mit Payrexx nicht mehr. Der Text sagt
jetzt, was das Programm tut und prüft: Weiterleitung statt Kartendaten, keine
Benachrichtigung wird geglaubt, sondern der Anbieter wird gefragt, und Betrag,
Währung und Zahlungsseite müssen zur Bestellung passen.

**Go-Version, Bibliotheken und htmx sind auf dem neuesten Stand.** Das Programm
wird mit Go 1.26.8 gebaut (auch das Container-Image und die mitgelieferten
Plugin-Module). Aktualisiert sind `golang.org/x/net`, `golang.org/x/image` und
die SQLite-Bibliothek `modernc.org/sqlite` samt ihrer Laufzeit. Die Prüfung mit
`govulncheck` findet keine Lücke, die das Programm erreicht. Zwei Meldungen
betreffen Teile, die das Programm nicht aufruft, und hatten noch keine
korrigierte Fassung. Dazu kommt htmx 2.0.11, dessen Prüfsumme gegen die
Angabe der Paketquelle verglichen wurde. Die Schritte zum Bauen des Images
laufen in GitHub Actions jetzt auf festen, geprüften Versionen statt auf
beweglichen Marken. Nach dem Update ist nichts zu tun.

**Der Dienst darf unter systemd weniger.** Die mitgelieferte Datei
`holzcloud.service` erlaubt dem Prozess nur noch IPv4, IPv6 und lokale Sockets,
sperrt privilegierte Systemaufrufe und Eingriffe in Ressourcen, verzichtet auf
alle Capabilities (Port 8080 braucht keine), verbirgt fremde Prozesse und
schützt Uhr, Hostnamen und Kernel-Log. Neue Dateien sind nur für den
Dienstbenutzer lesbar. Auf einem bestehenden Server wirkt das erst mit der
neuen Datei: kopieren, `sudo systemctl daemon-reload && sudo systemctl restart holzcloud`,
danach `journalctl -u holzcloud` ansehen und mit
`systemd-analyze security holzcloud` prüfen. Liegt das Datenverzeichnis nicht
unter `/opt/holzcloud/data`, muss `ReadWritePaths` angepasst werden; ein Port
unter 1024 braucht `CAP_NET_BIND_SERVICE`.

## 0.0.20 — 2026-10-06

**Der SEO-Check sagt, was an einer Seite besser sein könnte.** Im Editor gibt es
neben „Vorschau“, „Einstellungen“ und „Versionen“ den Reiter „SEO“. Er prüft die
gespeicherte Fassung der Seite und sagt zu jedem Punkt, was zu ändern ist: Titel
und Beschreibung fehlen oder sind zu kurz oder zu lang, derselbe Titel oder
dieselbe Beschreibung steht auf einer anderen Seite, im Text steht noch eine
zweite H1, Überschriftenstufen sind übersprungen, Bilder haben keine
Beschreibung, der Text ist sehr kurz, die Seite verlinkt auf keine andere, die
Adresse ist lang oder voller Füllwörter, oder zum Teilen fehlt ein Bild. Gesperrt
wird nichts. Unter „SEO“ in der Liste der Einstellungen steht dasselbe für die
ganze Website, nach Befund filterbar, und der KI-Zugang kennt es als lesendes
Werkzeug `seo_report`. Nach dem Update ist nichts zu tun.

**Neu: `/llms.txt`, Bilder in der Sitemap und mehr strukturierte Daten.** Jede
Website liefert unter `/llms.txt` eine Markdown-Übersicht für KI-Suche und
Assistenten: Name und Beschreibung, dann je Sprache die Seiten mit Titel,
Adresse und Beschreibung. Die Sitemap nennt jetzt unter jeder Seite die Bilder,
die sie zeigt. Beiträge tragen `BlogPosting` statt `Article`, und Produkte im
Laden tragen `Product` mit `Offer` (Preis, Währung, auf Lager oder nicht) und
einen Brotkrumenpfad.

**Die Sitemap führt Seiten mit „noindex“ nicht mehr auf.** Bisher stand dort auch
eine Seite, die man den Suchmaschinen ausdrücklich verbot; das widersprach sich.
`/llms.txt` und die Sitemap lesen jetzt dieselbe Auswahl, sodass sie nicht
auseinanderlaufen. Entwürfe, geplante, gesperrte und fremde Seiten stehen in
keiner von beiden.

## 0.0.19 — 2026-10-02

**Eine Weiterleitung behält die Sprache.** Wer eine Seite umbenennt, bekommt
eine Weiterleitung von der alten auf die neue Adresse, und weil eine Seite in
allen Sprachen denselben Adressnamen trägt, gilt sie für alle. Bisher führte sie
aber jeden Besucher in die Hauptsprache: `/fr/ancien` landete auf `/nouveau`
statt auf `/fr/nouveau`. Jetzt bleibt die Sprache erhalten. Eine Weiterleitung,
die für die Adresse mit Sprachkürzel eingetragen ist (`/fr/ancien`), geht der
allgemeinen vor; bisher wurde sie gar nie gefunden. Ziele ausserhalb der Website
bleiben, wie sie sind. Nach dem Update ist dafür nichts zu tun.

## 0.0.18 — 2026-10-02

**Die Vorlage „holzcloud“ färbt auch die Seite `holzbar` ein.** holzIce heisst
jetzt holzBar, und seine Seite bekommt den Adressnamen `holzbar`. Sie steht wie
bisher in Eisblau auf dunklem Marineblau, im hellen Modus in Blau auf einem
Hauch Eisblau. Eine Seite mit dem alten Adressnamen `holzice` behält dieselben
Farben, damit eine Installation, die ihre Seite noch nicht umbenannt hat, nichts
verliert. Nach dem Update ist dafür nichts zu tun; die neue `style.css` erreicht
die Besucher sofort, weil ihr Link eine neue Version trägt.

## 0.0.17 — 2026-10-02

**Der Rest des Programms heisst jetzt auch holzcloud-CMS.** Was 0.0.16 noch
übrig liess, ist nachgezogen: die Begrüssung auf dem Dashboard, der Mailstatus
und der Markenbildschirm, der Standardname der Verwaltung, die README, die
Dokumente und die Dateien unter `deploy/`. Die Mails heissen jetzt „Dein Zugang
zu holzcloud-CMS“ und „Testnachricht von holzcloud-CMS“.

**Authenticator-Apps zeigen den neuen Namen.** Wer die Zwei-Faktor-Anmeldung
neu einrichtet, sieht in seiner App „holzcloud-CMS“ mit dem Host dahinter.
Bestehende Einträge behalten ihre alte Beschriftung; sie bleiben gültig und
müssen nicht neu eingerichtet werden.

**Der Markenbildschirm behält das Zeichen des CMS.** Eine Installation, die den
Bildschirm einmal mit leerem Namensfeld gespeichert hat, trug den alten
Standardnamen „Holzcloud“ in der Datenbank. Sie gilt weiter als Standard und
zeigt deshalb nach dem Update das Zeichen des CMS und nicht einen Buchstaben im
Quadrat.

Unverändert bleiben die technischen Namen: die Variablen `HOLZCLOUD_*`, der
Header `X-Holzcloud-Proxy-Secret`, der Befehl `holzcloud` und die Vorlage
„holzcloud“.

## 0.0.16 — 2026-10-02

**Das CMS heisst holzcloud-CMS, und seine Ringe sind rund.** Wo die
Verwaltung, die Dokumentation und die Schnittstelle für KI-Assistenten den
Namen des Programms nennen, steht jetzt „holzcloud-CMS“ statt „Holzcloud CMS“;
Binary, Modul, Repository und Adressen heissen weiter wie bisher. Im Zeichen
des CMS stehen statt drei flacher Ellipsen vier runde Jahresringe, etwas tiefer
in der Wolke, wie im Querschnitt eines Stamms: oben links in der Verwaltung, auf
der Anmeldung, im Favicon und in Banner und Karte des Repositorys.

**Karten und Aufrufe in der Vorlage „holzcloud“ nutzen die ganze Breite.**
Karten und Aufruf-Kästen stehen auf jeder Seite über die volle Inhaltsbreite
statt nur in der Textspalte. Jede Karte hat jetzt die knappe Form der Stärken im
Auftakt einer Programmseite: Titel oben, Text gleich darunter, eine Kante in der
Farbe der Seite als oberer Rand. Der Knopf im Aufruf steht wieder in der Mitte;
eine Breitenbegrenzung für Absätze hatte ihn nach links geschoben. Nach dem
Update ist nichts zu tun.

## 0.0.15 — 2026-10-02

**Der Admin trägt die Farbe des CMS.** Der Akzent der Verwaltung war bisher ein
Indigo; jetzt ist er das Mint aus dem Zeichen des CMS. Im dunklen Modus steht
es unverändert (#8fd0ba), und auf mintfarbenen Knöpfen steht dunkle Schrift
statt weisser. Im hellen Modus ist es zu #1f6f5a abgedunkelt, damit Links und
Knöpfe auf Weiss gut lesbar bleiben (Kontrast 6 : 1). Auch die Grautöne und die
Kopfleiste haben einen Hauch desselben Grüns statt des bläulichen Stichs. Oben
links steht statt des violetten „H“ das Zeichen des CMS, die Wolke auf dem
Brett, und auf der Anmeldung dasselbe im dunklen Quadrat wie im Favicon. Wer
unter *Marke* einen eigenen Namen oder Buchstaben gesetzt hat, sieht weiterhin
seinen Buchstaben, jetzt auf Mint; ein hochgeladenes Logo bleibt, wie es war.
Nach dem Update ist nichts zu tun.

## 0.0.14 — 2026-10-02

**Programmseiten können mit einem Banner beginnen.** Eröffnet in der Vorlage
„holzcloud“ ein Bild über die volle Breite die Seite, steht es an der Stelle des
Seitentitels, wie das Banner eines Programms auf GitHub. Der Titel bleibt für
Screenreader und Suchmaschinen im Dokument. Folgt dem Banner ein Baustein
„Technik“, erscheinen dessen Stichworte direkt darunter als Abzeichen in der
Farbe des Programms, das erste gefüllt. Der Auftakt aus Vorspann, Fenster und
Karten funktioniert dahinter wie bisher. Seiten ohne ein solches Bild sehen aus
wie vorher, und nach dem Update ist nichts zu tun.

## 0.0.13 — 2026-10-02

**Holz plus Element: neue Zeichen für das CMS und die Vorlage „holzcloud“.**
Die Projekte von holzcloud teilen sich jetzt ein Brett aus Holz, und darauf
steht, was jedes Projekt ausmacht. Beim CMS ist es die Wolke in Mint mit
Jahresringen; sie steht im Favicon des Admins, im Banner und in der Karte, die
GitHub beim Teilen zeigt. In der Vorlage „holzcloud“ steht der Wolkenbaum auf
dem Brett, in der Leiste, im Favicon und gross auf der Startseite, wo das Brett
die Jahresringe darunter ersetzt. Im hellen Modus ist der Baum nun waldgrün
statt holzbraun, damit er sich vom Brett abhebt. Die Seite über
holzkube-manager trägt dessen neue Farbe Glut statt des Messings, dunkel wie
hell. Nach dem Update ist nichts zu tun.

## 0.0.12 — 2026-10-02

**Die Vorlage „holzcloud“ hat ein neues Zeichen und einen hellen Modus.**
Der Würfel ist dem Wolkenbaum gewichen, einer Wolke als Krone auf einem Stamm:
in der Leiste, im Favicon und gross auf der Startseite, dort über Jahresringen.
Auch die Textur im Hintergrund trägt jetzt Jahresringe statt Würfel. Neu ist ein
heller Modus, der gilt, wenn das Gerät hell eingestellt ist: Papier mit Waldgrün,
das Zeichen und die Ringe in Holzbraun, Überschriften in einer Serifenschrift
des Systems. Dunkel bleibt es Messing auf Nacht. Die Programmseiten haben in
beiden Modi ihre eigene Farbe, hell in einer kräftigeren Fassung. Geladen wird
dafür nichts von anderswo, und nach dem Update ist nichts zu tun.

## 0.0.11 — 2026-10-01

**Jede Website kann ihr eigenes Mailkonto haben.** In den Einstellungen einer
Website gibt es neu den Punkt „Versand“: Mailserver, Port, Verschlüsselung,
Anmeldename, Passwort, Absenderadresse und -name. Alles, was diese Website
verschickt – Benachrichtigungen zu Anfragen, die Kopie an den Absender, die
Bestellmails des Shops –, geht dann über dieses Konto und unter ihrer eigenen
Adresse hinaus. So kommt die Bestellbestätigung von `info@velowerkstatt.ch` und
nicht von der Adresse der Installation, und die Prüfungen der Empfänger (SPF,
DKIM, DMARC) gehen durch. Eine Website ohne eigenes Konto verschickt wie bisher
über das Konto der Installation; Einladungen und Passwort-Links tun das immer.
Auf der Seite „E-Mail“ steht, welche Websites ein eigenes Konto haben, und auf
„Versand“ gibt es einen Testversand an die eigene Adresse.

**Neue Umgebungsvariable `HOLZCLOUD_SECRET_KEY`.** Das Passwort eines
Website-Kontos wird in der Verwaltung eingegeben und liegt deshalb in der
Datenbank – aber nur verschlüsselt (AES-GCM). Der Schlüssel kommt aus
`HOLZCLOUD_SECRET_KEY` (mindestens 32 Zeichen, z. B. `openssl rand -base64 32`)
und gehört wie die übrigen Geheimnisse in die Service-Unit, nie in die
Datenbank. Eine Sicherung des Datenverzeichnisses allein verrät also kein
Passwort. Ohne die Variable kann ein Website-Konto nur ein Relay ohne Passwort
sein. Wer sie ändert, muss die Passwörter neu eingeben. Wer kein eigenes Konto
pro Website braucht, muss nach dem Update nichts tun.

## 0.0.10 — 2026-10-01

**Ein neues Stylesheet der Vorlage „holzcloud“ erreicht den Browser sofort.**
Die Vorlage bindet `style.css` jetzt als `/t/style.css?v=<Prüfsumme>` ein. Ändert
sich die Datei, ändert sich die Adresse, und der Browser lädt sie neu; bleibt sie
gleich, darf er sie ein Jahr behalten. Vorher galt eine Stunde, und genau das
hat das Klappmenü aus 0.0.9 auf dem Telefon zerlegt: Die neue Seite kam an, das
Stylesheet blieb das alte, und Knopf und altes Menü standen übereinander. Ein
Test hält die Prüfsumme und die Datei zusammen.

## 0.0.9 — 2026-10-01

**Die Vorlage „holzcloud“ hat auf dem Telefon ein Klappmenü.** Bis 1000 Pixel
Breite stehen in der Leiste nur noch das Logo und ein Knopf „Menu“; das Menü und
die Sprachen klappen darunter als Liste auf. Vorher brach das Menü in eine
zweite und dritte Zeile um, und weil die Leiste klebt, nahm sie gut ein Viertel
des Bildschirms ein. Das Klappmenü ist ein `<details>` und braucht kein
JavaScript. Auf breiten Bildschirmen bleibt alles, wie es war. Wer eine eigene
Kopie dieser Vorlage pflegt, findet das Neue im `layout.html` (ein
`<details class="site-burger">`) und in der `style.css`. Nach dem Update ist
sonst nichts zu tun.

## 0.0.8 — 2026-10-01

**Die Vorlage „holzcloud“ färbt auch die Seite `holzice` ein.** Eine Seite mit
dem Adressnamen `holzice` steht jetzt in Eisblau auf dunklem Marineblau, wie
das Banner des Programms auf GitHub. Alle anderen Seiten bleiben, wie sie
waren. Nach dem Update ist dafür nichts zu tun.

## 0.0.7 — 2026-09-28

**In der Vorlage „holzcloud“ stehen die Karten im Auftakt jetzt neben dem
Telefon.** Auf einem breiten Bildschirm rücken sie gleich unter das Fenster
hinauf und stehen links neben dem Teil des Telefons, der unter dem Fenster
hängt; damit sind sie wieder im ersten Bildschirm. Das Telefon behält seine
Grösse und seinen Platz über dem Fenster, und was auf die Karten folgt, beginnt
unter dem Telefon. Auf einem schmalen Bildschirm stehen die Karten wie bisher
unter dem Telefon. Das gilt nur, wenn der Vorspann der erste Baustein der Seite
ist; sonst und auf Seiten ohne zweites Bild bleibt alles, wie es war. Nach dem
Update ist dafür nichts zu tun.

## 0.0.6 — 2026-09-28

**Bildschirmfotos und Bilder im Format WebP oder PNG bekommen wieder kleine
Kopien.** Bisher bekam jedes WebP und jedes PNG verkleinerte Kopien im Format
PNG, weil beide Formate durchsichtige Stellen haben können. Bei einem
Bildschirmfoto oder einem Foto sind solche Kopien aber grösser als das Original
(ein WebP mit 2400 Pixeln und 125 KB hatte eine Kopie mit 800 Pixeln von 159 KB
und eine mit 1600 Pixeln von 452 KB). Die Regel, die eine Kopie verwirft, wenn
sie nichts spart, hat sie deshalb verworfen, und ein Telefon hat das ganze
Original geladen. Jetzt entscheidet das Bild selbst: Hat es keinen einzigen
durchsichtigen Pixel, sind die Kopien JPEG (die Kopie mit 800 Pixeln jenes WebP
wiegt etwa 40 bis 50 KB); ein Bild mit echter Transparenz behält wie bisher
PNG-Kopien.

**Die Mediathek zeigt das Vorschaubild, das es wirklich gibt.** Sie liest
seinen gespeicherten Namen, statt ihn aus dem Dateityp zu erraten. Das ist
nötig, weil das Format der Kopie jetzt von den Pixeln abhängt; ein Bild ohne
Vorschaubild zeigt wie bisher das Original.

**Die Vorlage „holzcloud“ zeigt ein zweites Bild im Auftakt als Telefon.**
Folgt auf das Bild im Fensterrahmen direkt ein zweites Bild, erscheint dieses
als Bildschirmfoto in einem Telefonrahmen, der unten rechts über dem Fenster
liegt. Die Karten stehen wie bisher darunter. Das Bildschirmfoto wird nicht
beschnitten, und der Rahmen nimmt die Farbe der Programmseite an. Ohne zweites
Bild sieht der Auftakt aus wie bisher.

**In der Vorlage „holzcloud“ steht die Überschrift eines „Bild und
Text“-Bausteins über Bild und Text.** Beginnt der Text mit einer Überschrift,
steht sie jetzt über die ganze Breite über dem Bild. Darunter stehen Bild und
Text nebeneinander, auf einem schmalen Bildschirm untereinander. Das HTML des
Bausteins ist unverändert, andere und hochgeladene Vorlagen sehen aus wie
bisher, und nach dem Update ist dafür nichts zu tun.

**Nach dem Update einmal `holzcloud thumbnails -force` ausführen** (in einem
Container: mit `kubectl exec` in den Pod und dort `/holzcloud thumbnails
-force`). Der Befehl ersetzt die alten PNG-Kopien undurchsichtiger Bilder durch
JPEG-Kopien, löscht die alten Dateien und räumt auch Kopien weg, die ein
Zuschnitt überflüssig gemacht hatte. Ohne ihn behalten bestehende Bilder ihre
alten Kopien; die funktionieren weiter und sind nur schwerer. Neue Uploads
bekommen die neuen Kopien sofort. Eine Seite, die ein Browser in den letzten
fünf Minuten zwischengespeichert hat, kann kurz noch eine gelöschte alte Kopie
anfragen; neu laden behebt das.

## 0.0.5 — 2026-09-28

**Ein KI-Assistent kann Bilder in voller Grösse hochladen.** Bisher musste er
die Datei als Base64 in den Werkzeugaufruf schreiben; bei einem Bildschirmfoto
sind das Hunderttausende Zeichen, also verkleinerte der Assistent das Bild in
der Praxis, bis es passte, und die Website bekam unscharfe Bilder, die niemand
so gewählt hatte. Das neue Werkzeug `create_upload_link` antwortet stattdessen
mit einer einmaligen Adresse, und der Rechner des Assistenten schickt die Datei
direkt dorthin (`curl --upload-file`). Die Datei durchläuft dieselben Prüfungen
wie bei `upload_media`, steht genauso im Aktivitätsprotokoll, und die Antwort
ist dieselbe.

**Die Adresse ist wenig wert für jemanden, der sie sieht.** Sie ist zufällig,
gilt einmal und für 15 Minuten und ist an den Schlüssel, die Website und den
Dateinamen gebunden. Der Schlüssel wird beim Eintreffen der Datei noch einmal
geprüft: Wer ihn widerruft oder auf „nur lesen“ stellt, beendet damit auch seine
offenen Adressen. Ein Neustart vergisst offene Adressen, und der Assistent holt
sich einfach eine neue.

Nach dem Update ist nichts zu tun, solange der Reverse-Proxy `/ai/upload/` mit
PUT und Dateien bis zur Upload-Grenze so durchlässt, wie er es für das
Upload-Formular der Verwaltung schon tut.

## 0.0.4 — 2026-09-27

**Die Seitenfarben sind die der Programme.** Die Seite über holzcloud-cms steht
jetzt in Mint auf dunklem Grün statt im Indigo der Verwaltung, die über
hauscloud in Blau auf Nachtblau, jeweils wie die Banner der Programme auf GitHub.
Neu ist, dass auch der Seitengrund mitgeht und nicht nur die Akzentfarbe.

## 0.0.3 — 2026-09-27

**Die Vorlage „holzcloud“ kennt einen Auftakt.** Folgen auf einer Seite der
Vorspann, ein Bild und Karten ohne Bild direkt aufeinander, steht das Bild über
die ganze Breite in einem Fensterrahmen, und die Karten stehen darunter als eine
Reihe kurzer Stärken. Einen neuen Baustein braucht das nicht, und dieselben
Bausteine an anderer Stelle sehen aus wie bisher.

**Eine Seite kann die Farbe ihres Themas tragen.** Das Layout der Vorlage
schreibt den Adressnamen der Seite als `data-seite` auf `<body>`. Das Stylesheet
färbt damit die Seiten `holzcloud-cms` und `hauscloud` in der Farbe der
jeweiligen Verwaltung ein, den Hintergrund eingeschlossen. Druck und „weniger
Transparenz“ bleiben dabei, wie sie waren.

## 0.0.2 — 2026-09-27

**Zwei Sätze in der Verwaltung stimmen wieder.** Die Shop-Übersicht schrieb bei
einem einzigen Produktentwurf „1 Entwürfe“; jetzt heisst es „ein Entwurf“. Und
die Design-Seite sprach von „einer von vier Vorlagen“, obwohl acht mitgeliefert
werden; sie sagt jetzt „eine der mitgelieferten Vorlagen“, damit die Zahl nicht
wieder veraltet.

## 0.0.1 — 2026-09-26

**Die Zählung beginnt neu, und die Software heisst jetzt ehrlich Alpha.**
Holzcloud CMS wird noch stark weiterentwickelt. Ein Update kann Funktionen,
Einstellungen, die Schnittstelle für Vorlagen und die KI-Werkzeuge ohne
Übergangsfrist ändern oder entfernen. Die bisherigen Nummern 1.4 bis 2.9.1
versprachen eine Reife, die es nicht gibt; ihre Releases und Tags sind
gelöscht. Der Code ist derselbe wie in 2.9.1 — dieses Release ändert nur, wie
er heisst und was er über sich sagt.

### Neu

**Die Verwaltung sagt es selbst.** Neben der Versionsnummer in der
Seitenleiste steht „Alpha“, unter dem Anmeldeformular eine Zeile dazu, und die
Startseite erklärt, was das heisst: vor jedem Update sichern und zuerst lesen,
was sich geändert hat. Die Hinweise hängen an der Versionsnummer und
verschwinden mit 1.0 von selbst.

**Die Release-Seiten auf GitHub** tragen den Text dieses Abschnitts und sind
als Vorabversion (Pre-release) gekennzeichnet, solange die Nummer mit 0
beginnt.

### Für Betreiber

Wer v2.x betreibt, stellt einmal von Hand auf 0.0.1 um: Werkzeuge, die nach
Versionsnummern aktualisieren (Renovate, Image-Tags), halten 0.0.1 für älter
als 2.9.1 und würden von selbst nicht wechseln. Die Datenbank bleibt wie sie
ist; keine Migration.

## 2.9.1 — 2026-09-26

**Bild und Text läuft im Theme *holzcloud* über die ganze Breite.** Seit 2.8.3
bekommt das Bild drei Fünftel des Bausteins, aber der Baustein selbst stand
noch in der Textspalte von 78 Zeichen, und rechts davon blieb ein Drittel der
Seite leer. Jetzt reicht er wie eine Galerie bis an den rechten Rand.

## 2.9 — 2026-09-26

**Anmelden über OpenID Connect.** Neben der Anmeldung über Authentik mit
Forward-Auth gibt es jetzt einen zweiten Weg über den eigenen
Identitätsanbieter: Das Anmeldeformular bekommt einen Knopf „Mit Authentik
anmelden“ (der Name ist einstellbar), und es funktioniert mit Authentik,
Keycloak, Zitadel und jedem anderen Anbieter, der OpenID Connect spricht. Ein
Reverse-Proxy mit Outpost und gemeinsamem Geheimnis ist dafür nicht nötig.

### Neu

**Der Server fragt den Anbieter nie.** Der übliche Weg tauscht einen Code beim
Anbieter gegen ein Token und holt dessen Schlüssel ab — beides Anfragen an einen
fremden Server zur Laufzeit, und genau das tut dieses Programm nicht. Stattdessen
schickt der Anbieter dem Browser ein signiertes ID-Token, der Browser bringt es
zurück (`response_type=id_token`, `response_mode=form_post`), und der Server
prüft die Signatur mit einem Schlüssel, den der Betreiber einmal ablegt: das
JWKS-Dokument oder ein PEM-Schlüssel des Anbieters (RS256, ES256), oder das
Client-Secret für einen Anbieter, der damit signiert (HS256). Geprüft werden
Aussteller, Empfänger, Ablauf und eine Nonce, die nur für diese eine Anmeldung
gilt; `none` und nicht eingestellte Verfahren werden abgelehnt. Die Prüfung ist
eigener Code mit der Standardbibliothek, ohne neue Abhängigkeit.

**Dieselben Regeln wie bei Forward-Auth.** Welches Konto, welche Rolle, welche
Websites und ob ein neues Konto angelegt werden darf, entscheidet derselbe Code
mit denselben Einstellungen (`HOLZCLOUD_SSO_ADMIN_GROUP`,
`HOLZCLOUD_SSO_WEBSITE_GROUPS`, `HOLZCLOUD_SSO_PROVISION`,
`HOLZCLOUD_SSO_DEFAULT_WEBSITE`). Verknüpft wird über den Benutzernamen
(`preferred_username`), also ist ein Konto, das schon für Forward-Auth verknüpft
war, auch hier dasselbe. Das Protokoll schreibt dieselben Zeilen, gekennzeichnet
mit `via: oidc`. Der zweite Faktor ist, wie bei Forward-Auth, der des Anbieters.

**Nach der Anmeldung geht es dorthin, wohin man wollte**, auch über den Umweg
zum Anbieter.

### Anders als Forward-Auth

Die Rechte werden bei der Anmeldung gelesen und nicht bei jedem Klick — bei
späteren Anfragen kommt nichts an, woran sie sich prüfen liessen. Eine Änderung
der Gruppen beim Anbieter wirkt ab der nächsten Anmeldung; eine Sitzung hält
höchstens einen Tag. Abmelden hier meldet beim Anbieter nicht ab. Schaltet man
OpenID Connect aus, enden alle Sitzungen, die darüber zustande kamen.

### Für Betreiber

Elf Einstellungen `HOLZCLOUD_OIDC_*`, alle wirkungslos, solange
`HOLZCLOUD_OIDC_ENABLED` aus ist; eine halbe Konfiguration verhindert den Start
und nennt die fehlende Variable. Die Anleitung für Authentik steht in
`deploy/DEPLOY.md`, die Liste in `docs/configuration.md`, die Begründung in
`docs/security.md`. Wechselt der Anbieter seinen Signaturschlüssel, muss die
Datei ersetzt werden; bis dahin wird die Anmeldung über den Anbieter abgelehnt,
das Passwort funktioniert weiter. Keine Datenbankänderung.

## 2.8.3 — 2026-09-26

**Die Themes *holzcloud* und *weide* zeigen wieder ihr eigenes Favicon.** Beide
Dateien trugen einen Kommentar, in dem `--` stand, und das ist in einem
XML-Kommentar nicht erlaubt. Der Browser verwarf das Bild ohne ein Wort; eine
Website auf diesen Themes hatte kein Zeichen im Tab, und wo die Verwaltung unter
derselben Domain läuft, erschien stattdessen deren Wolke. Ein Test parst jetzt
jedes eingebettete SVG. Wer ein eigenes Favicon hochlädt, war nie betroffen.

**Bild und Text taugt im Theme *holzcloud* für Bildschirmfotos.** Das Bild
bekommt drei Fünftel der Breite statt der Hälfte, eine grössere Rundung und
einen Schatten in der Akzentfarbe, und die Zeilen stehen mit mehr Luft
untereinander. Ein Bild in einer Karte trägt die Rundung der Karte und ist im
Seitenverhältnis 16:10 von oben links angeschnitten, wie ein Bildschirmfoto.

## 2.8.2 — 2026-09-26

**Ein langes Menü lässt sich am Telefon wieder ganz durchblättern.** In den
Themes *rudel*, *weide* und *default* klebt die Kopfleiste oben. Klappte man
auf einem Telefon ein Menü auf, das höher war als der Bildschirm, scrollte ein
Wischen die Seite dahinter — die unteren Punkte blieben unerreichbar. Jetzt
wird die offene Leiste selbst zum Bildlaufbereich, höchstens so hoch wie der
sichtbare Bildschirm, und der Bildlauf geht nicht an die Seite weiter.

## 2.8.1 — 2026-09-26

**Ein langer Website-Name bricht die Kopfleiste am Telefon nicht mehr.** Im
Theme *weide* rutschte der Menüknopf in eine eigene Zeile, sobald der Name nicht
mehr ganz neben ihn passte — bei „Kinderbauernhof Beispielhof“ schon auf einem
gewöhnlichen Telefon. Jetzt steht der Knopf immer rechts neben dem Namen; unter
600 px Breite ist der Name eine Stufe kleiner und bleibt so bis etwa 340 px auf
einer Zeile. Reicht der Platz auch dann nicht, bricht der Name in sich um, nicht
die Leiste.

## 2.8 — 2026-09-26

**Claude und ChatGPT verbinden sich jetzt selbst.** Wer das CMS in Claude (im
Browser oder in der App) oder in ChatGPT als MCP-Server einträgt, gibt nur noch
die Adresse `https://…/ai` an — Client-ID und Secret bleiben leer. Der Assistent
meldet sich über OAuth an, der Browser landet auf einer Seite der Verwaltung,
und dort wird zugestimmt. Bisher verlangten diese Assistenten eine Client-ID,
schickten dann auf eine Anmeldeseite, und die gab es nicht: 404.

### Neu

**Die Zustimmungsseite** unter *KI-Zugang* nennt, welcher Assistent fragt und
wohin der Browser danach zurückgeht, und lässt wählen, für welche Website die
Verbindung gilt und ob sie nur lesen oder auch schreiben darf. Sie ist nur für
Administratoren, und die Zustimmung verlangt das Passwort noch einmal — wie das
Ausstellen eines Schlüssels von Hand. Verwalten (Benutzer, Plugins, Schlüssel)
wird auf diesem Weg nie vergeben.

**Die Verbindung ist ein gewöhnlicher Schlüssel.** Sie steht in der Liste unter
*KI-Zugang*, gekennzeichnet als „selbst angemeldet“, und endet, wenn man sie
dort zurückzieht. Der Schlüssel selbst gilt eine Stunde und wird vom
Assistenten erneuert; jedes Erneuern ersetzt auch das Erneuerungsgeheimnis, so
dass eine Kopie davon genau einmal funktioniert. Eine Verbindung, die neunzig
Tage lang nicht benutzt wurde, erneuert sich nicht mehr.

**Nach der Anmeldung geht es dorthin, wohin man wollte.** Wer eine Adresse der
Verwaltung aufruft, ohne angemeldet zu sein, landet nach Passwort und zweitem
Faktor wieder dort und nicht auf der Startseite. Für die Zustimmungsseite ist
das nötig — sie trägt die ganze Anfrage des Assistenten in ihrer Adresse —, und
für jeden Link auf eine Seite der Verwaltung angenehm.

### Für Betreiber

Umgesetzt ist, was diese Assistenten brauchen, und nicht mehr: dynamische
Registrierung (RFC 7591), der Autorisierungscode mit PKCE (nur S256),
Erneuerung mit wechselndem Geheimnis und die beiden Metadaten-Dokumente unter
`/.well-known/` (RFC 8414, RFC 9728). Kein Weg führt an der Zustimmungsseite
vorbei. Registrieren kann sich jeder Client, das ist der Sinn der Sache; ohne
Zustimmung kann er nichts, und Registrierungen ohne Schlüssel verfallen nach
einem Tag. Die Adresse für die Rückkehr muss `https` sein (oder `http` auf
`localhost`) und wird ganz verglichen, nie als Anfang.

Wanderung 00058 legt zwei Tabellen an und ergänzt `ai_tokens` um drei Spalten;
sie ist umkehrbar. Wer sich nur über den Ausweisdienst anmeldet und kein
Passwort hat, kommt wie beim Ausstellen eines Schlüssels nicht über die
Passwortabfrage — der Weg darum herum steht in `deploy/DEPLOY.md`.

## 2.7 — 2026-09-25

**Alles, was die Verwaltung kann, geht jetzt auch über die KI-Verbindung.** Wer
einen eigenen Assistenten an `/ai` anschliesst, muss sich nie mehr in die
Web-Oberfläche einloggen: Websites anlegen, Seiten und Bausteine schreiben,
Bilder hochladen, Menüs, Design, Shop, Benutzer — rund 140 Werkzeuge statt
bisher neun.

### Neu

**Schlüssel ohne Web-Oberfläche.** `holzcloud ai key create -name "…" -level
admin` erzeugt auf dem Server einen Schlüssel, `list` zeigt sie, `revoke` zieht
einen zurück. Damit beginnt eine Installation ohne einen einzigen Klick im
Browser.

**Drei Stufen.** Ein Schlüssel liest (`read`), schreibt Inhalte (`content`) oder
verwaltet zusätzlich die Installation (`admin`): Benutzer, weitere Schlüssel,
Plugins, Sprachen, Marke. Einen Admin-Schlüssel gibt es nur auf dem Server, nie
über die Verbindung selbst und nie auf einem Bildschirm. Die Schlüsselseite im
Admin zeigt Admin-Schlüssel an und sagt, wie man einen erstellt.

**Derselbe Weg wie die Bildschirme.** Wo ein Bildschirm mehr tut als eine Zeile
speichern — Cache leeren, Dateien prüfen und verkleinern, Protokoll schreiben,
Mails verschicken —, ruft das Werkzeug dieselbe Funktion auf wie der Bildschirm.
Jede Änderung steht im Protokoll unter „KI: Name des Schlüssels“. Löschen
verlangt ein ausdrückliches `confirm: true`, und ein falsch geschriebener
Parameter wird mit seinem Namen abgelehnt statt still übergangen. Dateien kommen
als base64 mit; der Server holt nie selbst etwas aus dem Netz.

### Behoben

Beim Zusammenlegen der Wege sind drei Fehler der Web-Oberfläche aufgefallen:
**Eine frühere Fassung wiederherzustellen** hat Auszug, Beschreibung,
Vorschaubild, Zeitplan und die eigenen Felder geleert und eine Baustein-Seite in
reinen Text verwandelt — jetzt bleibt alles erhalten. **Eine Seite zu
duplizieren** hat bei einer Baustein-Seite nur den Text kopiert — jetzt auch die
Bausteine und Felder. **Eine Inhaltsart ohne Übersichtsadresse** landete unter
`/untitled`. Und der Link eines Benutzers mit unbekannter Nummer brachte einen
Fehler statt „nicht gefunden“.

## 2.6 — 2026-09-24

**Die Verwaltung ist neu geordnet.** Statt siebenundzwanzig Einträgen in der
Seitenleiste gibt es sechs Orte — Start, Seiten, Medien, Shop, Design,
Einstellungen — und unten das Konto. Jeder Ort ist ein Symbol über einem kurzen
Wort, auf dem Telefon eine Leiste am unteren Rand wie in jeder App. Eine Zahl an
einem Ort sagt, was dort wartet: Seiten zur Prüfung, Bilder ohne Beschreibung
(gelb), neue Bestellungen. Nichts ist weggefallen; es steht nur dort, wo man es
sucht.

### Geändert

**Einstellungen** sind eine Liste links und der gewählte Bereich rechts, wie die
Systemeinstellungen eines Rechners. Oben steht, was für diese Website gilt —
Allgemein, Menüs, Schlagworte, Textbausteine, Weiterleitungen, Inhaltsarten,
Felder, Bausteinarten —, darunter, was für die ganze Installation gilt. Man
springt von einem Bereich zum nächsten, ohne zurückzugehen.

**Der Seiteneditor** hat zwei Spalten: links wird geschrieben, rechts stehen
Vorschau, Einstellungen und Versionen als Reiter. Wer den Reiter wechselt,
verliert nichts, weil alles ein Formular bleibt. Unter dem Text steht
„+ Element“: Bild, Galerie, Karten, Zitat, Aufruf, Video und die eigenen
Bausteinarten der Website. Der Text bis dahin wird der erste Abschnitt, das
Element folgt ihm — ein Schritt statt zwei. Zwischen zwei Abschnitten steht
jederzeit ein weiteres „+ Element“, das genau dort einfügt und nicht am Ende.
Enter in einem Feld speichert, statt einen Baustein-Knopf auszulösen.

**Medien und Alben sind eine Bibliothek.** Links stehen die Sammlungen — alle
Medien, Bilder, Videos, Dokumente, unbenutzte, Bilder ohne Beschreibung — und
darunter die Alben, jeweils mit ihrer Anzahl. Es lassen sich bis zu zwanzig
Dateien auf einmal hochladen; wer Bilder ohne Beschreibung hochlädt, landet
danach gleich bei genau diesen. Bilder werden angekreuzt und mit einem Klick in
ein Album gelegt.

**Design** zeigt die Website neben ihren Werten. „In der Vorschau zeigen“ setzt
Farben, Schrift, Textbreite und Ecken in der Vorschau ein, ohne zu speichern,
und die Vorschau lässt sich auf Telefonbreite schalten. Neben Text- und
Akzentfarbe steht der Kontrast zum Hintergrund, grün ab 4,5:1. Die Vorschau im
Admin zeigt dabei zum ersten Mal die eigenen Farben der Website — bisher zeigte
sie das Theme, wie es ausgeliefert wird.

**Der Shop hat eine Übersicht**: Umsatz des Monats, offene Bestellungen, was fast
ausverkauft ist, Produkte online; darunter, was zu tun ist — eine Vorauskasse,
die seit Tagen offen ist, eine bezahlte Bestellung, die auf den Versand wartet,
ein Artikel, von dem noch zwei da sind —, und daneben der Umsatz der letzten
acht Wochen. Bestellungen, Produkte und Shop-Einstellungen sind Reiter darüber.

**Das Konto** zeigt auf einen Blick, wie sicher es steht: Zwei-Schritt-Anmeldung,
übrige Ersatzcodes, auf wie vielen Geräten man angemeldet ist. Die Geräte stehen
darunter, jedes mit „Abmelden“ — ein verlorenes Telefon meldet man vom
Schreibtisch aus ab. Geräte, auf denen man sich vor diesem Update angemeldet
hat, heissen dort „Eine frühere Anmeldung“.

### Neu

**Eine Website lässt sich als statische Dateien ausgeben.** `holzcloud export
-website <id|domain> <verzeichnis>` schreibt sie so, wie der Server sie
ausliefert, in ein leeres Verzeichnis — bereit für jeden Host, der nur Dateien
kann.

Der Export ist kein zweiter Renderer, sondern fragt denselben Router, den der
Server betreibt, und schreibt die Antworten auf. Eine Seite sieht darum im
Export genau so aus wie im Browser, und ein Theme muss nichts davon wissen. Er
beginnt bei der Startseite, der Sitemap, `robots.txt` und dem Feed und folgt
jedem Link, Stylesheet, Bild und `srcset`, das auf der Website bleibt. Die
zweite Seite einer Liste, `/blog?seite=2`, wird zu `/blog/seite/2/`, weil ein
statischer Host die Abfrage nicht ansieht, und die Links darauf werden
umgeschrieben. Eine Weiterleitung wird zu einer Seite, die ohne Skript
weiterleitet, und die 404-Seite der Website zu `404.html`.

Was nur ein laufender Server kann, fehlt mit Absicht und steht im Bericht, den
der Befehl ausgibt: die Suche, Formulare, geschützte Seiten sowie Warenkorb,
Kasse und Zahlung des Shops. Seiten, die ein Formular tragen, werden
geschrieben und einzeln genannt — das Formular steht darin und tut nichts.

Das Zielverzeichnis muss leer sein. Ein Export über einen alten hinweg würde
Seiten behalten, die inzwischen gelöscht sind.

## 2.5 — 2026-09-17

**Die Verwaltung ist auf dem Telefon benutzbar.** Nicht „geht auch irgendwie",
sondern gemessen: alle 29 Bildschirme auf einem 390 Pixel breiten Telefon, und
danach von Hand durchgefahren.

### Geändert

Vorher lief ein Drittel der Bildschirme über den Rand hinaus — das
Aktivitätsprotokoll um 338 Pixel, die Benutzerliste um 275, die Seitenliste um
187. Eine Seite, die man seitwärts schieben muss, um an einen Knopf zu kommen,
fühlt sich kaputt an, auch wenn der Knopf funktioniert. Jetzt läuft keine mehr
über. Die Listen bleiben Tabellen und scrollen in ihrer Karte, nicht mit der
ganzen Seite.

**Jedes Bedienelement ist mindestens 44 × 44 Pixel gross.** Das ist die Zahl,
auf die Apples Richtlinien und die Barrierefreiheitsregel WCAG 2.2 unabhängig
voneinander kommen; darunter trifft eine Fingerkuppe das Nachbarelement. Vorher
war auf jedem Bildschirm ein Dutzend bis drei Dutzend Elemente zu klein — das
Menüsymbol mass 32 × 32, das Benutzermenü 36 × 32, jede Zeile der Navigation 35
Pixel hoch. Jetzt keines mehr. Ein Ankreuzfeld ist die eine bewusste Ausnahme:
es ist 24 × 24 statt 13 × 13 und steht in einer 44 Pixel hohen Zeile, in der
auch die Beschriftung schaltet — ein Häkchen so gross wie ein Knopf wäre keins
mehr.

**Das grosse Schreibfeld des Seiteneditors ist nicht mehr zu klein beschriftet.**
Unter 16 Pixel zoomt ein iPhone die Seite beim Hineintippen und zoomt nicht
zurück: aus einem Tippen wird ein Zwei-Finger-Zug. Von allen Feldern ausgerechnet
das, in dem jemand einen Nachmittag verbringt, hatte 14.

Am Schreibtisch ändert sich nichts. Die grösseren Masse hängen daran, ob das
Gerät mit dem Finger bedient wird, nicht daran, wie breit der Bildschirm ist —
ein Telefon quer ist 926 Pixel breit und braucht sie trotzdem, eine Maus auf
einem schmalen Fenster braucht sie nicht. Ein Laptop mit Berührungsbildschirm
bekommt sie ebenfalls, und das ist beabsichtigt.

### Behoben

Das **Zeilenmenü einer Seite** — darin stehen Veröffentlichen, Duplizieren und
Löschen — erschien auf dem Telefon in der letzten Zeile einer Liste halb
abgeschnitten. Die Regel, die das verhindern sollte, stand seit ihrer
Niederschrift an einer Stelle, an der sie nie wirken konnte.

Die **Einstellungsseite einer Website** schob sich um 59 Pixel nach rechts
hinaus, sobald eine Domain einen längeren Namen hatte; der Knopf, der dabei
über den Rand ragte, war ausgerechnet „Entfernen".

Der **Markdown-Spickzettel** im Editor war 24 Pixel zu breit, sobald man ihn
aufklappte — also in dem einzigen Zustand, in dem ihn jemand liest. Er scrollt
jetzt in sich; die Beispiele brechen weiterhin nicht mitten im Wort.

## 2.4 — 2026-09-17

> Zu dieser Fassung gibt es **kein Tag und keine Ausgabe im Ausgabenverzeichnis**.
> Sie ist auf `main` eingeflossen und in 2.5 enthalten; wer 2.5 installiert, hat
> sie. Der Eintrag bleibt stehen, weil beschrieben gehört, was sich geändert hat
> — auch wenn niemand genau diesen Stand herunterladen kann.


Eine Fassung, die **nichts ändert, was Sie täglich sehen** — und deshalb
eine, deren Liste ungewöhnlich aussieht. Sie ist entstanden, weil die Liste der
bekannten Mängel zum ersten Mal leer war, und eine leere Liste ist kein
sauberer Baum, sondern einer, in dem nichts mehr steht, das jemand aufgeschrieben
hat. Also wurde nachgesehen, was niemand aufgeschrieben hatte.

Gefunden wurde es fast immer auf dieselbe Weise: **beim Schreiben eines Tests
für einen Bildschirm, nicht beim Lesen des Codes.** Das ist der eigentliche
Befund dieser Fassung.

### Behoben — was Ihnen hätte weh tun können

**Eine Domain liess sich über den falschen Bildschirm entfernen.** Der Knopf auf
der Einstellungsseite von Website A gab dem Speicher nur die Kennung der Domain
mit, und der löschte nach dieser Kennung allein. Ein Verklicken oder eine im
Browser liegengebliebene alte Seite genügte, um Website B eine Domain zu
nehmen — also einen Kundenauftritt vom Netz —, während der Bildschirm „Domain
entfernt" meldete und die eigene Liste unverändert dastand.

**Eine gelöschte Inhaltsart nahm ihre Einträge scheinbar mit.** Die Zählung sah
in der falschen Spalte nach: ein Eintrag einer eigenen Art ist intern eine Seite
und trägt den Schlüssel daneben. Drei Produkte zählten deshalb als *null*
Produkte — und zusätzlich als drei Seiten. Folge: Wer eine Art mit hundert
Einträgen entfernte, las „Inhaltsart entfernt" und sonst nichts, obwohl die
Warnung, dass die hundert Einträge bleiben, genau dafür da ist. Und die Zahl
„Seiten" auf demselben Bildschirm war um jeden Eintrag jeder eigenen Art zu
hoch.

**Ein Menü konnte sich beim Umbenennen selbst unsichtbar machen.** Der
Ortsschlüssel — das, wonach ein Theme das Menü sucht — wurde beim Anlegen
geprüft und beim Ändern nicht. „haupt" zu „Haupt Menü" zu machen wurde
angenommen, mit „Menü gespeichert" beantwortet, und die Navigation verschwand
von der Website, ohne dass irgendwo stand warum.

**Ein Logo-SVG wurde zu nachlässig geprüft.** Die Prüfung war eine Liste von
vier verbotenen Zeichenfolgen; `onerror=`, `onmouseover=`, ein Leerzeichen vor
dem Gleichheitszeichen und ein als XML-Entität geschriebener Doppelpunkt gingen
alle daran vorbei. Kein Einfallstor — die Sicherheitsrichtlinie des Browsers
verbietet Skript im Administrationsbereich ohnehin, und das hat sie die ganze
Zeit getan —, aber die Prüfung behauptete etwas, das sie nicht tat. Sie liest
das Dokument jetzt, statt darin zu suchen.

### Behoben — Sätze in der falschen Sprache

Elf Sätze, die ein Betreiber liest, gingen am Übersetzungs-Katalog vorbei. Das
Tückische daran: sie fehlten dort nicht, sie **existierten** dort nicht — der
Katalog meldete weder *offen* noch *verwaist*, weil er nichts von ihnen wusste.

Darunter zwei, die auf einer englischsprachigen Anlage deutsch blieben
(„%d Nachrichten werden erneut versucht.", „Zugeschnitten auf %d × %d Pixel."),
zwei deutsche Überschriften hinter Einladungs- und Zurücksetz-Links, die Meldung
nach dem Anlegen einer Website, und — auf jeder Anlage in jeder Sprache — das
Wort, das an eine Kopie angehängt wird: aus „Kontakt" wurde „Kontakt (Kopie)",
gleichgültig welche Sprache eingestellt war.

**Der Import-Bericht trug zwei Überschriften**, und die zweite log: Wer ein
Archiv einspielte, das dieses Programm selbst geschrieben hatte, las darunter
„WordPress-Import abgeschlossen".

### Neu für Entwickler

`tools/assembled` weist ab sofort jeden Satz ab, der mit `fmt.Sprintf` innerhalb
eines Aufrufs zusammengebaut wird, der sein Argument einem Betreiber zeigt. Die
Lücke war seit jeher bekannt; jetzt steht auch ein Tor davor, und die
Bauprüfung führt es aus.

### Was sonst geschah

Die Verwaltung ist von **35,9 % auf 59,3 %** durch Tests gedeckt, das Paket
`internal/branding` von 0 % auf 95,7 %. Jeder dieser Tests wurde erst rot
gefahren, bevor er grün sein durfte — 164 Mutationen, 158 gefangen, die sechs
übrigen mit Messung als gleichwertig festgehalten. Ausserdem wurden zwei seit
v2.0 offen festgehaltene Mängel geschlossen: die Bildfelder eines Textbausteins
überstehen jetzt ein Bündel, und eine Marke im Text wird nur noch dort ersetzt,
wo sie wirklich Text ist.

## 2.3 — 2026-09-15

### Behoben — die Sprache einer Seite

**Eine Galerie sprach die Sprache der Website und nicht die der Seite.** Auf
einer französischen Seite einer deutschen Website las ein Besucher deutsche
Bedienelemente im Lichtkasten und einen deutschen Vorlese-Namen am Schiebefeld.
Fünf Wörter, die dieses Programm selbst prägt — *Vorheriges Bild*, *Nächstes
Bild*, *Große Ansicht schließen*, der Satz zwischen den Video-Marken und der
Name der Galerie —, wurden beim **Speichern** übersetzt und standen seitdem in
der Sprache fest, die die Website in jenem Augenblick hatte.

Das hatte zwei Folgen, und beide waren zu sehen: eine Website, die ihre Sprache
wechselte, antwortete weiter in der alten, bis jede Seite noch einmal
gespeichert wurde. Und eine Seite in einer zweiten Sprache bekam die Wörter der
Website statt ihre eigenen.

Beim Speichern wird jetzt gar nichts mehr übersetzt. Die fünf Wörter stehen als
Marke in der Seite, und ein Durchgang bei der Auslieferung setzt sie in der
Sprache **der Seite** ein. **Eine vor dieser Fassung gespeicherte Seite wird
nicht angefasst**: sie trägt die Wörter weiterhin so, wie sie gespeichert
wurden, und heilt beim nächsten Speichern. Es gibt keine Migration und nichts zu
tun.

Vorher gemessen statt geraten: eine Seite ohne Galerie kostet das 311
Nanosekunden und kein einziges Byte zusätzlichen Speichers.

### Behoben — die Namen der Plugins

**Vier der fünf mitgelieferten Plugins nannten sich auf Deutsch, auch auf einer
englischen Installation.** Name, Beschreibung und der Eintrag in der
Seitenleiste stehen in der Datei, die ein Plugin über sich selbst mitbringt, und
wurden nie übersetzt — seit 2.0 die Quellsprache umgestellt hat, war das auf dem
ersten Bildschirm zu sehen, den jemand aufmacht.

Ein Plugin bringt seine Übersetzungen jetzt selbst mit, und die fünf
mitgelieferten tun das in Deutsch, Spanisch, Französisch und Italienisch. Wer
die Verwaltung auf Englisch liest, liest *Year*; wer sie auf Deutsch liest,
*Jahreszahl*.

### Hinzugefügt — die Fassungsnummer sagt, was sich geändert hat

Die Fassungsnummer unten links in der Verwaltung ist ein Verweis. Dahinter liegt
diese Datei: jede Ausgabe, die neueste oben, jede unter einer eigenen Adresse,
die sich weitergeben lässt.

Nichts meldet sich von selbst — kein Abzeichen, kein Fenster, das nach einer
Aktualisierung aufgeht. Wer wissen will, was neu ist, klickt auf die Nummer.

### Behoben — Kleinigkeiten

- Die Plugin-Liste und der Bildschirm eines Plugins schrieben ihre Überschrift
  zweimal untereinander.
- Der Rückweg vom Bildschirm eines Plugins stand neben der Überschrift statt
  dort, wo er auf jedem anderen Bildschirm steht.

### Für Betreiber

**Die Fassungen 2.0, 2.1 und 2.2 gibt es jetzt auch als Ausgabe zum
Herunterladen**, mit dem fertigen Linux-Programm und seiner Prüfsumme. Sie waren
im Changelog beschrieben und nie veröffentlicht worden.

**Vier Abhängigkeiten sind aktualisiert**, alle aus der festen Liste, auf der
dieses Programm steht: der SQLite-Treiber (1.57.0 → 1.58.0), die Migrationen
(goose 3.27.3 → 3.28.0), der Markdown-Übersetzer (goldmark 1.8.5 → 1.8.6) und
die Kryptografie, an der die Passwörter hängen (x/crypto 0.55.0 → 0.57.0). Der
Treiberwechsel ist der einzige, bei dem etwas schiefgehen könnte, und er wurde
nachgesehen statt angenommen: ein Programm aus diesem Stand hat eine Datenbank
geöffnet, die eine ältere Fassung geschrieben hatte, meldete Schemastand 56 und
antwortete auf die Prüfung mit „integrity: ok". **Es ist nichts zu tun**, aber
es steht hier, weil ein Treiber unter einer Datenbank kein Nebensatz ist.

Eine Warnung, die dabei herauskam und die eine eigene Zeile verdient: die
mitgelieferten Plugin-Module von 2.1 und 2.2 waren gegen eine ältere Fassung der
Plugin-Schnittstelle gebaut. Die Prüfung, die genau das findet, lief zwei Tage
lang rot, ohne dass es jemand gelesen hat. Sie läuft jetzt auch beim Erstellen
einer Ausgabe, damit ein veraltetes Modul nicht in einer Ausgabe mitreist.

### Für Entwickler von Erweiterungen

`plugin.json` kennt ein neues, freiwilliges Feld `lang`: je Sprache eine Tabelle
von der englischen Fassung eines Satzes auf die Übersetzung, für `name`,
`description` und `admin.label`. Ohne das Feld verhält sich ein Manifest genau
wie bisher. Die Regel ist dieselbe wie beim Katalog eines Themes: der englische
Satz **ist** der Schlüssel, ein fehlender Schlüssel fällt auf den Satz zurück,
und `de-CH` fragt zuerst `de`. Die Paketbeschreibung von `sdk` sagt es mit
einem Beispiel.

## 2.2 — 2026-09-14

### Behoben — eine geschützte Seite

**Eine passwortgeschützte Seite durfte von einem vorgelagerten Cache
aufbewahrt werden.** Wer das Passwort eingegeben hatte, bekam die Seite mit
`Cache-Control: public, max-age=300` — und mit einer `Vary`-Angabe, aus der das
Cookie verschwunden war, an dem der Zugang hängt. Ein CDN oder ein Firmenproxy
vor diesem Server konnte sie damit fünf Minuten lang jedem geben, der die
Adresse kannte. Das Formular *davor* war korrekt geschützt; die Seite dahinter
nicht.

Dieselbe Zeile gab einem Laden, der beide Preismodi anbietet, öffentliches
Zwischenspeichern für Preise, die einem Cookie folgen — Geschäftskundenpreise
konnten so an Privatkunden gehen.

Es gibt jetzt drei Antworten statt einer, und jede sagt, was sie ist: öffentlich
für das, was für alle gleich ist; privat für Preise, die dem Besucher folgen;
gar nicht zwischenspeicherbar für eine Seite hinter einem Passwort. Bei nur
einem Preismodus bleibt der Katalog teilbar — die stumpfe Behebung hätte jede
Seite jeder Website uncachebar gemacht.

`docs/security.md` sagt die Regel jetzt und sagt auch, was vorher falsch war.

### Behoben — Einmalanmeldung

- **Der Abmelde-Knopf meldete niemanden ab.** Wer sich bei eingeschalteter
  Einmalanmeldung mit Passwort angemeldet hatte, landete beim Abmelden auf dem
  Anmeldeformular — und der nächste Klick meldete ihn über den Ausweisdienst
  sofort wieder an. Er geht jetzt zum Ausweisdienst, wenn dieser gerade für
  jemanden bürgt. Ist der Proxy kaputt — der Fall, für den die Passwortanmeldung
  da ist —, bleibt alles, wie es war.
- **Eine abgewiesene Identität füllte das Tätigkeitsprotokoll.** Jede einzelne
  Anfrage schrieb eine Zeile; ein Proxy, der dauernd dieselbe abgewiesene
  Identität behauptet, liess die Tabelle unbegrenzt wachsen. Jetzt höchstens
  eine Zeile je Identität und Grund alle 15 Minuten. Abgewiesen wird weiterhin
  jede Anfrage.
- **Das Protokoll sagt jetzt, warum und auf welchem Weg.** Eine abgewiesene
  Anmeldung nennt ihren Grund, eine misslungene Sitzungserneuerung hinterlässt
  überhaupt erst eine Zeile, und eine Abmeldung unterscheidet den Knopf vom
  automatischen Ende. Zeilen, die bei der Bereitstellung eines Kontos entstehen,
  tragen jetzt dieses Konto und sind über den Benutzerfilter auffindbar.
- **Das Benutzerformular sagt, woher die Rechte kommen.** Bei einem verknüpften
  Konto und eingerichteten Gruppen steht neben den Häkchen, dass eine Änderung
  hier nur bis zur nächsten Anfrage hält.

### Behoben — Galerie

**Eine Albumgalerie sprach zwei Sprachen auf einmal.** Der Name ihres
Schiebefelds wurde beim Speichern eingefroren, die Bedienelemente daneben bei
der Auslieferung aufgelöst. Nach einem Sprachwechsel der Website antwortete sie
„Imagen siguiente" neben `aria-label="Galerie"`, bis jede Seite mit einer
Galerie neu gespeichert war. Beides entsteht jetzt in einem Zug. Alte Seiten
laufen unverändert weiter und heilen beim nächsten Speichern — es braucht keine
Migration.

### Behoben — Kleinigkeiten

- Verwaltungsantworten trugen `Vary: Cookie` zweimal.
- `holzcloud`s Übersetzungswerkzeug liess einen verwaisten Schweizer Eintrag
  stehen, auch beim zweiten Lauf.

### Für Betreiber

`release.yml` kann einen Release-Tag jetzt selbst anlegen: *Actions → Release →
Run workflow*, mit Tag-Name und Commit. Bisher musste der Tag von Hand gepusht
werden, bevor der Workflow überhaupt anlief.

---

## 2.1 — 2026-09-13

### Hinzugefügt

**Die öffentliche Seite spricht die Sprache des Besuchers.** Eine Website, die
auf Französisch erscheint, liest sich auf Französisch — nicht nur die Seiten,
sondern auch das Drumherum des Themes und alles, was ein Plugin einem Besucher
sagt. Bis 2.0 war das nicht so: Wer sich auf einer deutschen Seite bei der
E-Mail-Adresse vertippte, bekam *"The e-mail address does not look right."* zu
lesen. Das war ein Fehler von 2.0 und ist der erste Punkt, den diese Fassung
behebt.

**Ein Theme bringt seine eigenen Wörter mit.** Neben den Vorlagen darf jetzt ein
Verzeichnis `lang/` stehen, mit `de.json`, `fr.json` und so weiter. In der
Vorlage holt `{{t "Weiterlesen"}}` das Wort daraus. Die acht mitgelieferten
Themes bringen je vier Kataloge mit, auf Deutsch, Französisch, Italienisch und
Spanisch. Was ein Theme nicht übersetzt hat, nennt `holzcloud template check`
beim Namen; abgewiesen wird deswegen nichts.

**Und der Betreiber hat das letzte Wort.** Unter *Wörter* lässt sich je Website
und je Sprache überschreiben, wie das Theme etwas nennt. Die Reihenfolge ist:
das eigene Wort, dann das des Themes, dann der Schlüssel selbst.

TEMPLATE-SPEC §2.5 sagt seit dieser Fassung das Gegenteil von dem, was drei Tage
vorher darin stand. Die alte Begründung ist zitiert und beantwortet, nicht
gelöscht.

### Hinzugefügt — das Kontaktformular

Das Formular war schlicht hässlich und konnte wenig. Jetzt:

- **Es sieht in allen acht Themes nach etwas aus.** Drei von ihnen hatten vorher
  keine einzige Regel dafür und haben es in den Voreinstellungen des Browsers
  gezeichnet.
- **Ein Fehler steht an dem Feld, um das es geht** — nicht als ein Satz über dem
  ganzen Formular.
- **Wer schreibt, bekommt eine Eingangsbestätigung**, wenn du sie einschaltest.
  Eine Kopie der eben gesendeten Nachricht, an die Adresse, die ohnehin darin
  steht, und an keine andere.
- **Antworten geht aus der Verwaltung**, ohne Wechsel ins Mailprogramm. Die
  Antwort bleibt bei der Nachricht.
- **Eine Einwilligung, die du selbst formulierst**, mit einem Satz je Sprache.
  Was jemand angekreuzt hat, steht Wort für Wort bei seiner Nachricht, mit dem
  Zeitpunkt — auch in einem Jahr, wenn du den Satz umformuliert hast.
- **Abgewiesene Absendungen verschwinden nicht mehr.** Honigtopf, Zeitfalle und
  Stundengrenze legen sie in eine Quarantäne mit dem Grund. Ein Fehlalarm lässt
  sich dort finden und freigeben.
- **Keine Anfrage fällt mehr still weg.** Was niemand gelesen hat, wird nicht
  gelöscht, um Platz zu schaffen.
- **Dateien dürfen mitkommen**, wenn du es einschaltest. Höchstens drei, geprüft
  an ihrem Inhalt, und erst auf der Platte, wenn die Spamfallen durch sind.
- **Ein Feld, das nur manchmal gefragt wird.** Hängt es von einer früheren
  Antwort ab, erscheint es nach einem Klick auf *Weiter* — ohne JavaScript, wie
  alles hier.

### Behoben

**Eine Antwort auf ein abgesendetes Formular kam auf der Startseite nie an.**
Die Adresse wurde aus der Kennung der Seite gebaut, also `/home`, und `/home`
leitet auf `/` weiter — ohne die Angabe, worum es ging. Wer auf der Startseite
ein Formular abschickte, sah das Formular wieder und weder ein Danke noch einen
Grund. Dasselbe verlor bei einer Seite in einer zweiten Sprache deren Vorsatz.
Das Formular trägt die Adresse jetzt selbst mit.

### Für Entwickler von Erweiterungen

`ContentIn` und `RequestIn` tragen zwei neue Felder: `Path`, die Adresse, unter
der diese Seite ausgeliefert wird, und `Lang`, die Sprache, in der das
geschieht. Beides ist nicht aus dem Bisherigen abzuleiten — die Startseite hat
die Kennung `home` und liegt unter `/`, und eine Seite in der zweiten Sprache
der Website wird in dieser zweiten ausgeliefert und nicht in der ersten.
`Site()` beantwortet ausserdem, in welchen Sprachen eine Website erscheint.

---

## 2.0 — 2026-09-13

### Geändert — mit Bruch

**Der Vorlagen-Vertrag spricht Englisch. Ein Theme, das für 1.x geschrieben
wurde, hört auf zu funktionieren.** Sieben Namen, die ein Theme-Autor eintippt,
heissen ab dieser Fassung anders:

| bis 1.10 | ab 2.0 |
|---|---|
| `.Page.Felder` | `.Page.Fields` |
| `.Page.Feldliste` | `.Page.FieldList` |
| `.Page.Art` | `.Page.Kind` |
| `.Page.Uebersetzungen` | `.Page.Translations` |
| `.Site.Bausteinfelder` | `.Site.SnippetFields` |
| `.Site.Bausteinliste` | `.Site.SnippetList` |
| `.Site.Sprachen` | `.Site.Languages` |

Das ist Absicht und geschieht in genau einer Fassung, statt beide Schreibweisen
jahrelang nebeneinander zu führen. Der Grund ist der Zweck dieser Fassung: die
Quelle dieses Programms ist auf Englisch umgestellt, damit sie jemand lesen
kann, der kein Deutsch spricht — und der Vertrag ist der Teil davon, den nicht
nur wer hineinsieht, sondern jeder Theme-Autor tippt. Ein halber Umstieg wäre
dauerhaft schlechter als ein ganzer.

**Was zu tun ist.** In jeder `.html`-Datei des Themes die linke Spalte durch die
rechte ersetzen; die Bedeutung ändert sich an keiner Stelle, nur der Name. Alle
acht mitgelieferten Themes sind umgestellt. `holzcloud template check` nennt
eine übersehene Stelle beim Namen, bevor ein Upload angenommen wird.

**Was sich *nicht* ändert:** die gespeicherten Werte. Eine Feldart heisst
weiterhin `langtext`, eine Bausteinart weiterhin `zitat`, und die CSS-Klassen
der Bausteine heissen weiterhin `hc-aufruf`, `hc-zitat`, `hc-galerie`. Die
stehen in jeder Datenbank und reisen in jedem Archiv; sie umzubenennen wäre ein
zweiter Bruch ohne Gewinn für irgendjemanden. Ein Theme-Stylesheet bleibt also
unangetastet.

**Die Werkzeuge des KI-Zugangs sprechen Englisch. Ein gespeicherter Prompt, der
ein Werkzeug beim deutschen Namen nennt, hört auf zu funktionieren.** Aus
`seite_anlegen` wird `create_page`, aus `felder_auflisten` wird `list_fields`,
und ebenso heissen die Argumente und die Antwortschlüssel neu: `"titel"` wird
`"title"`, `"zustand": "entwurf"` wird `"status": "draft"`. Die ganze Liste
steht in [docs/ai-access.md](docs/ai-access.md).

Derselbe Grund wie beim Vorlagen-Vertrag: was eine Maschine liest, gehört zur
Quelle und nicht zu dem, was ein Betreiber tippt. Ein Assistent, der die
Werkzeugliste abfragt — und so ist MCP gedacht — merkt von der Umstellung
nichts. Wer einen Werkzeugnamen fest in einen Prompt geschrieben hat, bekommt
eine klare Absage (`there is no tool "seite_anlegen"`) statt eines stillen
Fehlverhaltens.

**Was sich *nicht* ändert:** alles, was ein Betreiber selbst eingetippt hat. Ein
Feldschlüssel heisst weiterhin `preis`, eine eigene Inhaltsart weiterhin
`produkt`, und `list_fields` meldet eine Feldart weiterhin als
`mehrfachauswahl`. Das sind Werte in der Datenbank, nicht Vokabular des
Protokolls.

**Die deutschen Spaltennamen der Datenbank heissen englisch** — Wanderung 00054
benennt vierundzwanzig Spalten um, darunter `pages.art` zu `pages.content_kind`.
Das geschieht beim Start von selbst und ist von aussen nicht zu sehen; es steht
hier, weil eine Sicherung aus 1.x mit einer Fassung 1.x zurückgespielt werden
muss und nicht mit dieser.

### Hinzugefügt

**Ein Plugin kann jetzt übersetzen.** Das SDK bekommt `T` und `Tf`, der Host
eine Operation `translate`, und `tools/i18n` liest `plugins/` als dritte Wurzel.
Ein Plugin schreibt seinen Satz auf Englisch, der Host schlägt ihn im eigenen
Katalog nach, und der Bildschirm erscheint in der Sprache, die der Betreiber
gerade liest. Es braucht dafür keine Berechtigung: nach einem Wort zu fragen
ist nicht, nach den Daten von jemandem zu fragen. Die beiden mitgelieferten
Plugin-Bildschirme sind umgestellt.

**TEMPLATE-SPEC §2.5 sagt jetzt, dass ein Theme einsprachig ist** — und wie eine
mehrsprachige Website stattdessen gebaut wird: die Wörter des Rahmens kommen aus
Textbausteinen, die Felder tragen, nicht aus der Vorlage. Das war vorher wahr
und stand nirgends.

### Behoben

**Vier Spaltenüberschriften der Seitenliste standen auf einer englischen
Oberfläche deutsch da** — „Art", „Sprache", „Adresse" und „Veröffentlicht". Sie
trugen ihr deutsches Wort noch als Katalogschlüssel, und nach der Umstellung der
Quellsprache fand die Übersetzung sie nicht mehr und fiel auf den Schlüssel
zurück. Dieselbe Ursache hatten die Beschriftungen der Schriftenliste im Design,
die Auswahl „Art" im Seitenformular und die Zuschnittformate der Mediathek.

**Das Einlesen eines Holzcloud-Archivs meldete „WordPress-Import
abgeschlossen".** Beide Wege teilen sich denselben Bericht, und die Überschrift
ist mitgereist.

**Rund vierzig Sätze, die ein Betreiber liest, standen in keinem Katalog** und
waren deshalb in keiner Sprache ausser Deutsch zu haben: die Meldungen der
WordPress-Einfuhr, die Sammelaktion der Seitenliste, die Hinweise beim
Hochladen eines Bildes, die Kontomails, der Konflikthinweis am Seitenformular
und die ganzen Verwaltungsbildschirme des Ladens. Sie waren mit `+` oder
`fmt.Sprintf` zusammengesetzt, und was so entsteht, sieht der Sammler nicht.
Jetzt sind es 1610 Einträge in de, es, fr und it — 250 mehr als in 1.10.

### Unter der Haube

**Die Quelle dieses Programms ist auf Englisch.** Jeder Kommentar, jeder
Bezeichner, jeder Testname und jeder Katalogschlüssel — rund 110 000 Zeilen. Der
Katalog hat die Richtung gewechselt: der englische Satz ist jetzt der Schlüssel,
und `de.json` ist eine Übersetzung wie `fr.json` auch. Für einen Betreiber ändert
sich dabei nichts; die Verwaltung spricht weiterhin Deutsch, sobald der Browser
Deutsch verlangt.

`go run ./tools/english` hält das fest und läuft in CI. Ein deutscher Kommentar
lässt den Bau scheitern — mit genau vier benannten Ausnahmen, die jede ihren
Grund an Ort und Stelle tragen: die Kataloge, die Vorrichtung, mit der eine
hochgeladene Vorlage geprüft wird, die Sätze, die ein *Kunde* liest (Kasse,
Bestellmails, Monatsnamen), und die Dateien, deren Kommentare von der deutschen
Sprache handeln und sie deshalb benennen müssen.

## 1.10 — 2026-09-11

### Hinzugefügt

**Anmeldung über den Ausweisdienst der Organisation.** Wer sich bei der eigenen
Anmeldung des Betriebs — Authentik — bereits ausgewiesen hat, kommt in die
Verwaltung, ohne ein zweites Mal ein Passwort einzugeben. Ein vorgeschalteter
Caddy fragt den Ausweisdienst, wer da klopft, und reicht die Antwort weiter.
Welche Gruppen jemand dort hat, entscheidet, ob er die Anlage verwaltet oder
Inhalte pflegt und welche Websites er betreten darf; das wird bei **jeder**
Anmeldung neu gelesen. Nimmt man jemandem beim Ausweisdienst eine Gruppe weg,
ist der Zugang hier beim nächsten Klick weg — auch mitten in einer laufenden
Sitzung, nicht erst, wenn sie abläuft. Das Ganze ist ausgeschaltet, solange es niemand einschaltet,
und der Weg über das Passwort bleibt unverändert daneben bestehen. Er ist auch
der Weg zurück, wenn der Ausweisdienst einmal nicht antwortet.

**Für eine Anlage, die das nicht benutzt, ändert sich genau eines, und das ist
das Wichtigste an diesem Eintrag: Der Dienst horcht jetzt auf `127.0.0.1` und
nicht mehr auf allen Netzwerkkarten.** Wer Caddy auf demselben Rechner
betreibt — die beschriebene Einrichtung — merkt davon nichts. Wer den Dienst von
einem anderen Rechner aus erreicht, braucht `HOLZCLOUD_LISTEN=0.0.0.0`. **Das
Container-Abbild setzt das selbst**: im Container ist die Rückschleife immer die
falsche Adresse, weil ein veröffentlichter Port, ein Kubernetes-Service und die
Proben alle über die Adresse des Containers kommen. Wer das Abbild betreibt,
muss nichts ändern.

**Wer die Anmeldung über den Ausweisdienst einschaltet, braucht Caddy in
Fassung 2.11.2 oder neuer.** Ältere Fassungen ab 2.10.0 tragen CVE-2026-30851:
`forward_auth` setzte die Kopfzeilen mit der Auskunft über die Person zwar,
löschte aber die gleichnamigen Kopfzeilen nicht, die der Besucher selbst
mitgeschickt hatte. Antwortete der Ausweisdienst einmal ohne eine davon, kam
die Angabe des Besuchers unverändert hinten an. Der mitgelieferte
`deploy/Caddyfile.example` löscht sie jetzt ausdrücklich, in beiden
Schreibweisen, und Holzcloud löscht sie unabhängig davon noch einmal selbst.
Was einzustellen ist, steht in `deploy/DEPLOY.md`.

**Ein Hinweis, der eine Sicherheitszusage verschiebt:** Eine Sitzung des
Ausweisdienstes erfüllt die Bestätigung in zwei Schritten. Diese Anlage verlangt
sie dann nicht noch einmal — welcher zweite Schritt tatsächlich verlangt wird,
entscheidet also ab sofort die Anmeldung der Organisation und nicht mehr
Holzcloud. Für Verwaltende, die sich mit Passwort anmelden, bleibt sie
unverändert Pflicht. Der Satz steht auch in der Verwaltung, unter *Mein Konto*
und über der Liste der Personen.

**Ein Konto gehört zu genau einer Identität beim Ausweisdienst, und eine
E-Mail-Adresse genügt nie.** Eine Anmeldung erreicht das Konto, das mit ihrem
Benutzernamen verknüpft ist — nicht das Konto, dessen Adresse zufällig mitkommt.
Ein Konto, das die Anlage beim ersten Besuch selbst anlegt, ist von Anfang an
verknüpft. **Ein von Hand angelegtes Konto ist über den Ausweisdienst nicht
erreichbar, bis es verknüpft wird:**

    holzcloud user sso -email ada@example.com -username ada

`-unlink` hebt die Verknüpfung auf. Ein Konto wird bewusst nicht beim ersten
Mal über die Adresse verknüpft: sonst entschiede, wer an dem Tag schneller ist,
an dem die Anmeldung eingeschaltet wird. Wer einen Benutzer beim Ausweisdienst
umbenennt, muss ihn hier neu verknüpfen.

**Mit eingeschalteter Anmeldung prüft die Anlage beim Start strenger.** Das
gemeinsame Geheimnis braucht mindestens 32 Zeichen (`openssl rand -hex 32`).
`HOLZCLOUD_TRUSTED_PROXIES` darf nicht jede Adresse zulassen — `0.0.0.0/0` oder
`::/0` halten den Dienst an, denn die vertrauten Proxys entscheiden, ob eine
Auskunft über eine Person überhaupt gelesen wird. Und jede Website-Nummer in
`HOLZCLOUD_SSO_WEBSITE_GROUPS` muss es geben; eine, die keine Website benennt,
hält den Dienst ebenfalls an, statt jede Person dieser Gruppe beim Anmelden
kommentarlos abzuweisen.

**Eine Sitzung des Ausweisdienstes gilt nur so lange, wie er dieselbe Person
bestätigt.** Meldet sich im selben Browser jemand anderes beim Ausweisdienst an,
endet die Sitzung, und diese Person wird angemeldet. Schaltet man die Anmeldung
über den Ausweisdienst ab, enden alle Sitzungen, die sie gemacht hat, bei ihrer
nächsten Anfrage — Sitzungen mit Passwort bleiben unberührt. Kommt eine
Auskunft über die Person mit zwei Werten an, wird sie nicht geglaubt.

**Drei Dinge, die die Anmeldung über den Ausweisdienst noch nicht kann**, stehen
in `deploy/DEPLOY.md` ausgeschrieben: Ein Konto, das nur so hereinkam, kennt kein
Passwort und kommt an den fünf Aktionen nicht vorbei, die es noch einmal
verlangen (`holzcloud user passwd` hilft). Abmelden aus einer Passwortsitzung
meldet beim Ausweisdienst niemanden ab. Und eine von Hand entzogene Website kehrt
beim nächsten Klick zurück, solange die Gruppen die Websites bestimmen.

### Behoben

**Ein Nein in einer eigenen Bausteinart erschien auf der Seite als Ja.** Eigene
Bausteinarten tragen dieselben Feldarten wie eine Seite, aber ihre Werte wurden
beim Speichern nur gekürzt, nie geprüft. Über ein eingespieltes Archiv oder ein
von Hand abgeschicktes Formular konnte so ein Ja/Nein „nein" heissen — und der
Baustein las alles, was nicht „0" war, als Ja. Ebenso standen eine Zahl
ausserhalb ihres Bereichs, eine Uhrzeit wie „25:99" oder eine Auswahl, die es
nicht gibt, unverändert auf der öffentlichen Seite. Wer nur im Bausteineditor
klickt, hat das nie gesehen: das Formular schickt für ein Häkchen immer „1".

Jetzt gilt für ein Bausteinfeld dieselbe Prüfung wie für ein Seitenfeld. Was sie
ablehnt, wird beim nächsten Speichern der Seite verworfen, ohne Meldung — so wie
bisher schon ein Wert, dessen Feld aus der Bausteinart entfernt wurde. Ein
bereits gespeichertes „nein" wird sofort richtig gelesen. Eine Mehrfachauswahl
steht in einem Baustein jetzt als Liste da, ein Wert je Punkt, mit der Klasse
`hc-eigen__liste`; bisher standen die Werte untereinander in einer Zeile.

**Der Feed zeigte nach einer Albumänderung das alte Datum.** Die Einträge trugen
die neuen Bilder schon, aber `<updated>` und `Last-Modified` des Feeds kannten
nur Seiten und Textbausteine. Ein Feedleser, der sich auf das Datum verlässt,
hatte keinen Grund nachzusehen. Die Seite selbst hatte das schon richtig.

**Das Löschen einer Website konnte einen Redakteur zum Redakteur aller Websites
machen.** Wer auf Websites eingeschränkt ist, war das bisher allein durch seine
Zuordnungen, und keine Zuordnung hiess: alle Websites. Wurde die einzige Website
eines Redakteurs gelöscht, verschwand mit ihr seine einzige Zuordnung — und aus
„nur diese eine" wurde „alle". An diesem Redakteur hatte niemand etwas geändert.
Dasselbe konnte ein Speichern der Rechte hinterlassen, das mittendrin
scheiterte. Betroffen seit Fassung 1.3, und nur wer Redakteure einschränkt.

Jetzt steht ausdrücklich da, ob jemand eingeschränkt ist. Wer eingeschränkt ist
und seine letzte Website verliert, erreicht **keine** mehr. Die Liste der
Personen zeigt das als „0 von N Websites", und das Formular fragt, was „nichts
angekreuzt" heissen soll — „alle Websites" oder „keine Website" —, damit ein
unverändertes Speichern nichts erweitert. Ein Häkchen schränkt immer ein.

**Bitte nach dem Aktualisieren einmal durchsehen.** Die Umstellung erkennt
eingeschränkte Personen an ihren Zuordnungen. Wer *vor* dem Aktualisieren die
einzige Website verloren hat, hat keine mehr — und ist darum für die Anlage
jemand, den nie jemand eingeschränkt hat. Kein Programm kann die beiden
unterscheiden. In der Liste der Personen stehen diese Redakteure bei „alle
Websites"; wer dort jemanden findet, der eingeschränkt sein sollte, setzt die
Häkchen neu.

**Ein Redakteur konnte die Navigation einer fremden Website ändern.** Die
Zugangsprüfung nimmt die Website-Nummer aus der Adresse und prüft, ob der
Angemeldete auf *diese* Website darf. Die Menü-Handler prüften danach korrekt,
dass das Menü zu dieser Website gehört — **die vier Handler für die einzelnen
Menüeinträge taten es nicht.** Sie prüften nur, dass der Eintrag zum genannten
Menü gehört, und nicht, dass das Menü zur genannten Website gehört.

Wer also nur für Website A freigeschaltet war, konnte über
`/admin/websites/A/menus/<B>/items/<B>` die Einträge von Website B anlegen,
ändern, löschen und umsortieren. Der Beweis steht als Prüffolge im Repository:
`internal/admin/menu_scope_test.go` schlägt gegen den Stand vor der Behebung
fehl und zeigt, wie die Navigation einer fremden Website auf eine fremde Adresse
umgebogen wird.

Betroffen ist nur, wer Redakteure auf einzelne Websites einschränkt
(`user_websites`, seit Fassung 1.3). Alle sieben Menü-Handler gehen jetzt durch
zwei Prüffunktionen; `internal/menu/store.go` trägt einen Hinweis, dass er die
Zuordnung selbst **nicht** erzwingt, damit die nächste Erweiterung nicht
dieselbe Lücke aufmacht.

Bei der Gelegenheit wurden 51 weitere Admin-Routen durchgesehen, die eine
Website-Nummer und eine zweite Kennung entgegennehmen. Alle anderen prüfen
korrekt — Seiten, Fassungen, Medien, Textbausteine, Schlagwörter,
Weiterleitungen, gespeicherte Ansichten, Produkte, Bestellungen, Inhaltsarten,
Bausteinarten und Felder. Das Menü war der einzige Ausreisser, und zwar weil es
als einziges die Zuordnung im Aufrufer statt im Speicher prüft.

**Ein Redakteur konnte das Produkt einer fremden Website überschreiben.**
Dieselbe Lücke wie oben, eine Ebene weiter: Das Formular zum Bearbeiten eines
Produkts nimmt die Produktnummer aus der Adresse und speichert, ohne zu prüfen,
zu welcher Website dieses Produkt gehört. Die Anzeige desselben Formulars und
das Löschen prüfen es korrekt — **allein das Speichern tat es nicht**, und der
Speicher konnte es nicht auffangen, weil `UPDATE products … WHERE id = ?` die
Website gar nicht erwähnte.

Wer nur für Website A freigeschaltet war, konnte über
`/admin/websites/A/produkte/<B>` Titel, Untertitel, Beschreibung,
Artikelnummer, **Preis**, Steuersatz, Lagerbestand, Gewicht, Lieferhinweis,
Adresse und Veröffentlichungsstatus eines Produkts von Website B neu schreiben.
Verschieben ging nicht — die Website-Spalte wird beim Speichern nicht angefasst
—, überschreiben schon. Der Beweis steht als eigene Fassung im Repository:
`internal/admin/product_scope_test.go` schlägt gegen den Stand davor fehl und
zeigt, wie ein Tisch für 2490.00 auf 0.05 gesetzt und veröffentlicht wird.

**Bitte im Bestand nachsehen.** Der Fehler hatte eine zweite Wirkung, die keine
Programmänderung rückgängig macht: Beim Speichern werden auch die Schlagwörter
neu gesetzt, und dabei wurden die des fremden Produkts gelöscht und ein
Schlagwort der *eigenen* Website angehängt. In `product_terms` konnte so eine
Zeile entstehen, deren beide Hälften zu verschiedenen Websites gehören. Wer
Redakteure auf einzelne Websites einschränkt, sollte einmal nachzählen:

    SELECT pt.product_id, pt.term_id FROM product_terms pt
      JOIN products p ON p.id = pt.product_id
      JOIN terms t ON t.id = pt.term_id
     WHERE p.website_id <> t.website_id;

Jede Zeile, die das ausgibt, ist von Hand zu löschen.

Betroffen ist wie oben nur, wer Redakteure auf einzelne Websites einschränkt
(`user_websites`, seit Fassung 1.3). Anders als beim Menü sitzt die Prüfung
diesmal **im Speicher**: `products` hat eine Website-Spalte, also tragen
`Update` und `Delete` sie in der `WHERE`-Bedingung und melden `ErrNotFound`,
wenn keine Zeile passt. Die geänderte Signatur zwingt den Übersetzer, jeden
Aufrufer zu nennen — ein Hinweis im Kommentar hätte das nicht getan.
`term.SetForProduct` bindet Produkt und Schlagwort jetzt über dieselbe Website
zusammen, damit die Zeile oben gar nicht mehr entstehen kann.

Auch hier wurde die Nachbarschaft durchgesehen: sämtliche Handler und
Speichermethoden für Produkte, Warenkörbe, Bestellungen und Zahlungen. Das
Speichern des Produkts war der einzige Fund. Der öffentliche Warenkorb ist
sauber, und zwar mit Absicht — er sucht den Artikel über die Adresse innerhalb
der Website und trägt seit jeher den Kommentar, dass eine Nummer aus dem
Formular in einen fremden Katalog reichen würde.

**Ein Redakteur konnte die E-Mail einer fremden Website erneut verschicken.**
Beim Durchsehen der Bestellhandler gefunden, gleiche Bauart, andere Tabelle.
Auf der Bestellseite treffen drei Kennungen aufeinander: die Website aus der
Adresse (geprüft), die Bestellnummer aus der Adresse (innerhalb dieser Website
gesucht) — und die Nachrichtennummer aus dem abgeschickten Formular, die
ungeprüft an den Postausgang weitergereicht wurde.

Das ist keine Verunstaltung, sondern eine Zustellung: Wer nur für Website A
freigeschaltet war, konnte über die Schaltfläche „Nochmals senden" eine
Nachricht von Website B wieder in die Warteschlange stellen. Deren Kundschaft
bekommt die Mail ein zweites Mal, und der Fehlertext samt Versuchszähler, den
der andere Betrieb gerade auswerten wollte, war gelöscht. Der Beweis liegt als
eigene Fassung bei: `internal/admin/order_scope_test.go`.

`outbox.Retry` nimmt jetzt die Website entgegen und trägt sie in der
`WHERE`-Bedingung; „bereits verschickt", „gibt es nicht" und „gehört nicht
Ihnen" sind absichtlich dieselbe Antwort, damit die Bestellseite nicht dazu
benutzt werden kann, die Existenz fremder Nachrichten abzufragen.

**Ein Redakteur konnte den Titel und den Entwurfsstand fremder Seiten lesen.**
Dieselbe Bauart, aber die zweite Kennung ist diesmal keine Ressource, die
jemand ändern will, sondern eine **Verknüpfung** — und eine Verknüpfung liest
sich in beide Richtungen.

Auf einer mehrsprachigen Website steht im Seitenformular ein verstecktes Feld
mit der Nummer der Seite, deren Übersetzung diese ist. Diese Nummer wurde
ungeprüft in die Spalte geschrieben, und die beiden Abfragen, die eine
Übersetzungsgruppe wieder auslesen, nannten die Website ebenfalls nicht. Wer
nur für Website A freigeschaltet war, konnte die Nummer von Hand auf eine Seite
von Website B setzen, speichern — und bekam beim nächsten Öffnen desselben
Bildschirms den Titel jener Seite angezeigt, mit dem Abzeichen „Entwurf", wenn
sie unveröffentlicht war. Eine Seite pro Speichervorgang, durch Abzählen der
Nummern.

War die fremde Seite veröffentlicht, kam etwas dazu: die Sprachumschalter
**beider** Websites zeigten fortan einen Eintrag, der auf die jeweils andere
zeigte, auf deren eigener Adresse.

`SetTranslation` nimmt jetzt die Website entgegen, verweigert eine fremde
Zielseite und schreibt in diesem Fall gar nichts; die Sprache der Seite wird
trotzdem gesetzt, denn das Speichern hat stattgefunden, und der abgewiesene
Versuch steht im Protokoll. Beide Leser tragen die Website in der Bedingung —
nicht nur der schreibende Weg, denn eine Verknüpfung, die schon in der Spalte
steht, darf auch nicht mehr zurückgelesen werden.

**Erweiterungen bekamen Seiten zu sehen, die noch nicht oder nicht mehr
öffentlich sind.** Wer eine Erweiterung schreibt, ist jemand anderes — deshalb
steht die Regel „nur veröffentlichte Seiten" im Wirt und nicht in der
Erweiterung. Sie stand dort auch, aber sie fragte die falsche Bedingung ab: die
Liste, die eine Erweiterung anfordert, wurde mit dem Filter des
Verwaltungsbereichs gebaut, und der kennt nur die Spalte `status`.

Also kam alles mit, was `status = 'published'` trägt und trotzdem nicht
öffentlich ist: eine Seite, deren Veröffentlichungsdatum noch in der Zukunft
liegt, eine, deren Ablaufdatum vorbei ist, und eine, die hinter einem Passwort
steht. Auf einer Seite mit der Bestell-Erweiterung stand damit das Produkt der
nächsten Saison samt Preis in der öffentlichen Liste. Die Einzelabfrage war
schlimmer: sie gab den **vollständigen Text** einer passwortgeschützten Seite
heraus, ohne dass das Passwort je eingegeben wurde und ohne eine Zeile im
Protokoll.

Beides ist zu. Für die Liste gibt es `page.ListPublic`, das dieselbe Bedingung
benutzt wie die Übersicht, der Feed, die Suche und beide Archive — „darf in
einer Liste stehen" ist eben etwas anderes als „darf unter der eigenen Adresse
ausgeliefert werden", und auf der eigenen Adresse steht das Passwortfenster
davor. Die Einzelabfrage antwortet auf eine geschützte Seite jetzt genau das,
was sie auf eine nicht vorhandene antwortet.

**Der Tabellenimport löschte die Schlagwörter der Seiten, die er aktualisierte.**
Eine Datei mit einer Schlagwörter-Spalte, in der nicht jede Zeile etwas stehen
hat, nahm jeder aktualisierten Seite mit leerer Zelle sämtliche Schlagwörter
weg — ohne eine Zeile im Bericht. Bei fünfhundert Zeilen, von denen dreihundert
in dieser Spalte leer sind, sind das dreihundert Seiten.

Die Regel dafür war längst getroffen und an drei anderen Stellen umgesetzt: eine
leere Zelle sagt **nichts** über ihr Fach, weil eine Tabelle den Unterschied
zwischen „ist jetzt leer" und „steht nicht drin" gar nicht ausdrücken kann. Der
Text, der Zustand und jedes eigene Feld folgten ihr bereits; die Schlagwörter
waren als einzige auf der alten Regel stehen geblieben. Eine Vorgabe, die auf
dem Zuordnungsbildschirm eingetragen wurde, zählt weiterhin als Aussage.

**Der Tabellenimport schrieb in Übersetzungen.** Seit Fassung 1.6 ist eine
Adresse je Sprache eindeutig, und die Verwaltung schlägt für eine Übersetzung
absichtlich dieselbe Adresse vor. Der Import legt seine Seiten immer in der
Hauptsprache an, suchte die Adresse aber **ohne** Sprache — und bekam
zurück, was die Datenbank zuerst hergab. Gibt es `/kontakt` nur auf
Französisch, so galt die deutsche Zeile als Aktualisierung: mit der Einstellung
„aktualisieren" wurden Titel, Text und Zustand der französischen Seite
überschrieben, eine Fassung angelegt und „1 aktualisiert" gemeldet; mit
„übergehen" wurde die deutsche Seite nie angelegt, obwohl ihre Adresse frei war.

**Ein Pflichtfeld für Beiträge machte jeden Tabellenimport unmöglich.** Der
Importer prüfte die Zeilen gegen *alle* eigenen Felder der Website statt gegen
die, die auf eine Seite gehören — er legt aber ausschliesslich Seiten an. Ein
Feld mit „gilt für: Beiträge" und Häkchen bei „Pflicht" wies damit jede Zeile
jeder Datei ab, mit einer Meldung, die ein Feld nennt, nach dem das
Seitenformular nie fragt. In die andere Richtung: ein Wert für ein solches Feld
wurde gespeichert, wo ihn nie jemand liest, und beim nächsten Speichern aus dem
Formular wortlos verworfen. Beim Aktualisieren entscheidet jetzt die Art der
**bestehenden** Seite — ein Beitrag wird gegen die Felder eines Beitrags
geprüft, sonst verlöre er beim Import genau die Werte, die er trägt.

**Ein gespeichertes „nein" wurde als „ja" gedruckt.** Die Prüfung der eigenen
Felder hatte für jede Feldart einen Zweig ausser für „Ja/Nein". Dort kam alles
durch, und gelesen wird beim Anzeigen alles als *ja*, was nicht „0" ist. Über
das Formular war das nicht zu erreichen, über ein Archiv oder den Assistenten
schon: ein Feld mit dem Wert „nein" erschien auf jedem ausgelieferten Theme als
„ja". Es gibt jetzt genau eine Lesart eines Ja/Nein — `field.NormalizeBool` —,
die Prüfung weist zurück, was sie nicht lesen kann, und beim Speichern wird die
Schreibweise festgelegt, damit ein Wort nicht sein Gegenteil bedeutet.

**Eine Uhrzeit erreichte das Theme als `09:30:00`.** Die Spezifikation
verspricht `HH:MM`; manche Browser schicken die Sekunden mit, und der
Tabellenimport reichte die Zelle roh durch. Beide Seiten sind behoben — beim
Lesen und beim Schreiben —, damit auch das stimmt, was schon in der Spalte
steht.

**`NaN` lag in jedem Bereich.** Ein Bereichsfeld hat zwei Grenzen, und für
`NaN` sind beide Vergleiche falsch, es liegt also zwischen allen. Eine
Tabellenzelle mit `NaN` — was Excel bei einem Rechenfehler schreibt — kam
durch die Prüfung und stand danach auf der Seite. Dieselbe Lesart machte auch
eine als `NaN` eingetragene *Grenze* zu einer Grenze, die nichts durchsetzt.

### Gehärtet

**Textbausteine und Produktgalerien tragen die Website jetzt im Speicher.** Bei
den Textbausteinen war nichts kaputt: alle vier Aufrufer verglichen die Website
selbst, und einer hatte den Vergleich sogar schon in eine eigene Funktion
gezogen — mit dem Kommentar, dass genau diese Ungleichheit der Grund dafür sei.
Er hatte recht, und der Vergleich ist jetzt dort, wo er hingehört: in der
`WHERE`-Bedingung, wo der Übersetzer jeden Aufrufer nennt. Richtig, weil sich
vier Leute erinnert haben, ist nicht dasselbe wie richtig.

`product_media` ist die dritte Tabelle dieses Projekts, deren Zeilen über eine
zweite Kennung allein angesprochen werden — die beiden anderen sind die, in
denen dieser Fehler schon zweimal ausgeliefert wurde. Sie hat noch keinen
Aufrufer, und genau deshalb steht der Wächter jetzt darin: vor dem ersten
Aufrufer statt nach dem ersten Bericht.


## 1.9 — 2026-09-05

### Fixed

**A changed template reached nobody who already knew the website.** Every
template asset went out with `Cache-Control: public, max-age=31536000, immutable`
— on an address that never changes. To a browser, `immutable` means: do not ask,
not even on a reload. A corrected stylesheet therefore reached only those who had
never opened the page, for a year.

Without a version in the address the rule is now one hour with a strong ETag: the
second request is a revalidation and comes back as a 304 with no body. Anyone who
versions the address (`/t/style.css?v=…`) still gets the long promise — and then
the address keeps it.

**Images from an imported archive had no dimensions.** The upload path measures
every image and creates the scaled-down versions; the archive path only created
the row. On a website built that way, no image had `width`/`height` in the HTML —
the layout jumps as things load — and there was **no `srcset`**, so a phone
downloaded every original at full size. On a website with eighty-five images that
is the difference between a few hundred kilobytes and several megabytes.

A background job now fills that in: at startup and hourly thereafter, a hundred
images per pass. It is self-limiting — an image that has its dimensions is never
looked at again — and needs no attention. The `thumbnails` subcommand does the
same by hand and remains for when you do not want to wait.

Filled in afterwards and not inside the import itself: a website with a hundred
images would otherwise decode a hundred images inside one HTTP request, and an
import that runs into a timeout is worse than images that come into focus a few
minutes later.

## 1.8 — 2026-09-05

### Fixed

**The Weide template now states its own gallery crop.** Its comment had always
described it — "the gallery image is cropped and fills its frame" — but the rule
for it came from `bausteine.css` and was dropped there in 1.7. Between 1.7 and
this version the images in a Weide gallery stood side by side in their own
shapes, which with a mix of portrait and landscape gives a crooked row. If you run
1.7 with this template, please apply this version.

## 1.7 — 2026-09-05

### Fixed

**The gallery cropped every image to 4:3.** A screenshot at 1.94:1 lost nearly a
third of its width that way — on the left and the right, which is exactly where an
application keeps its margins, its toolbars and its navigation. What remained
visible was a detail from the middle that looks like a mistake at upload.

The gallery now shows an image in its own shape, the way the three other image
places — image, image and text, and the images of a website's own block kinds —
always have. A grid stays even as long as the images in a gallery share a shape;
where they differ in height they align at the top. The card keeps its tile: there
the image is a teaser and not the content.

A template that wants a fixed tile still sets one itself. Rudel does that with
`aspect-ratio: 1` for its dog pictures — and since then also states the crop that
goes with it, which it previously inherited from here. **If you run a template of
your own that sets an aspect ratio in the gallery, please check that
`object-fit: cover` stands beside it**; without that line the image is now
squashed instead of cropped.

## 1.6 — 2026-09-04

### Fixed

**Editing a page discarded its blocks of the website's own kinds.** Saving an
existing page in the editor lost every block whose kind the website had created
for itself — silently, without a message, and with an apparently successful save.
The nine built-in kinds survived, everything else was discarded during cleanup,
because the save path lacked the list of the website's own kinds. From the same
cause, the button for one of your own kinds created no block, and the kinds
disappeared from the menu after every change, so the loss could not even be undone
in the editor.

The text was not lost in the process: the fields of a discarded block are still in
the page's body text. What was lost was the arrangement. If you use your own block
kinds, please look through the pages that have been saved in the editor since you
installed; a website's archive (`holzcloud.json`) contains the original blocks
with all their field values and is the reliable source for rebuilding.

Newly created pages were never affected — only editing.

## 1.5 — 2026-09-03

### Fixed

**An address now exists per language.** Until now an address was unique once per
website, across all languages. The French version of `/holzcloud-cms` silently got
a "-2" appended when it was created, and because translation links are resolved by
address, they all then pointed at whichever language was imported last. A
five-language website had five home pages, four of them wrongly linked, not a
single `hreflang` in the head, and a language picker that fell back to the home
page. Anyone running a multilingual website who uses product names as addresses
was certainly affected; migration 00045 tidies it up with nothing to do by hand.
Addresses already renamed do stay as they are, however — a "-2" is not taken back,
because by now it may have become a linked location.

**The home page had two addresses.** It was available at `/` and at `/home`, both
with themselves as the canonical address and both in the sitemap — with five
languages, ten addresses for five pages. `/home` now redirects permanently (301)
to the root of its language and is no longer in the sitemap.

**The button in the call-to-action block was invisible in the Holzcloud
template.** Brass lettering on a brass surface, because the rule for links in body
text comes later than the one for the button.

**Several paragraphs in one text block stood without spacing between them**, also
in the Holzcloud template.

**The import report announced text fields as missing images.** "the file 'Next.js'
is missing" — what was checked was the spelling of the value rather than the kind
of the field.

### Added

**The Holzcloud template dresses four of a website's own block kinds**, when a
website creates them: `vorspann`, `merkmal`, `stand` and `technik`. With those you
can set an opening sentence, a list of facts, a status line and a row of keywords,
for which the editor otherwise has no markup.

### Changed

**The publication date appears in the Holzcloud template only on a post**, no
longer on every page.

## 1.4 — 2026-09-03

This is the first public release and therefore the first entry in this file. The
project was developed in a private repository before that. There are no entries
here for that time, because there were no public releases in it; inventing some
would be worth less than nothing. The "Versioning" section in the README says the
same thing from the other direction.

### What 1.4 is

A self-hosted CMS as a single Go binary, without CGO, with SQLite as its store.
One installation carries several websites with several domains each, strictly
separated from one another. Pages are made in Markdown or out of blocks; which
fields, block kinds and content kinds a website knows it decides for itself,
without a new version of the program being needed for it. Along with that:
uploadable templates, a multilingual public website and a multilingual admin,
media, menus, SEO, a compulsory second factor for administrator accounts, and the
export and import of a whole website as a readable archive. The complete list is
under "Features" in the README; repeating it here would mean maintaining it in two
places.

### Added

The eighth built-in template is called "Holzcloud" and brings the design of
holzcloud.ch along as a theme, together with the fonts that belong to it. The
fonts are in the template itself and are shipped with it; this theme too loads
nothing from a foreign server while it runs.

### Changed

**Builds are for linux/amd64 only.** arm64 and the Raspberry Pi are out of the
build plan and out of the description. Anyone who expected an arm build gets none
any more and has to build it themselves. In exchange, a release workflow publishes
a finished binary with a checksum on every `v*` tag, instead of every installation
compiling it by hand.

The admin now shows the notice required by AGPL §13: the running version and the
reference to the source, in all five interface languages. Anyone running this
software for others thereby fulfils an obligation that was previously open.

### Security

Go is raised to 1.26.6. That closes eight vulnerabilities in the standard library
that this program actually reached; `govulncheck` reports none afterwards. The
call now runs as its own step in the security workflow, so that the next
vulnerability is not first noticed during a release check. That is the reason not
to keep running an older version.
