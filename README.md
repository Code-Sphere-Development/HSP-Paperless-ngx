# HSP-Paperless-ngx

Paperless-ngx-Plugin für HomeSphere. Es liest die REST-API eines (oder mehrerer) [Paperless-ngx](https://docs.paperless-ngx.com/)-Server
und zeigt Dokumentenzahlen, Posteingang, Hintergrundaufgaben, Speicher, Zustand und Version als Sensoren – dazu ein Ereignis
„Neues Dokument“ für Automationen (z. B. Benachrichtigung bei neuer Rechnung). Plugin-ID: `paperless`.

> **Ungetestet gegen einen echten Server.** Alle Tests laufen gegen Fakes auf Loopback. Die verwendeten Endpunkte und Felder
> (`/api/token/`, `/api/statistics/`, `/api/status/`, `/api/tasks/`, `/api/remote_version/`, `/api/documents/`) stammen aus der
> öffentlichen Paperless-ngx-Dokumentation und dem Gedächtnis des Autors, nicht aus einem Lauf gegen Paperless. Rückmeldungen sind willkommen.

## Hinzufügen

Über **„Gerät hinzufügen“ → Paperless-ngx-Server hinzufügen**:

1. **Adresse** eintragen, z. B. `http://192.168.1.10:8000` oder `https://paperless.example.org` (auch mit Unterpfad). Ohne `http://`/`https://`
   prüft das Plugin zuerst https (ohne Zugangsdaten zu senden). Ist https nicht erreichbar, aber http antwortet, erscheint „Nur unverschlüsselt
   erreichbar (http)“; erst nach ausdrücklicher Bestätigung werden Zugangsdaten über http gesendet. Bei einem Zertifikatsfehler gibt es nie einen Rückfall auf http.
   Eine ausdrücklich getippte `http://`-Adresse ist erlaubt und zeigt eine Warnung (Klartext).
2. **Anmeldung** wählen:
   - **API-Token** (in Paperless unter „Mein Profil“) – empfohlen, oder
   - **Benutzername und Passwort**: Das Plugin tauscht sie einmalig über `/api/token/` gegen einen Token. **Das Passwort wird nicht gespeichert,
     nicht protokolliert und nicht zurückgegeben**; gespeichert wird nur der erhaltene Token.
3. Optional einen Namen (sonst der Servername).

Mehrere Server sind möglich (höchstens 20). Die Übersichtsseite (Verwaltung → Plugins → Paperless-ngx) listet die Server nach Namen mit
Version, Dokumenten, Posteingang und Status und bietet „Entfernen“. Der Token liegt in `instances.json` im Datenverzeichnis des Plugins
(atomar geschrieben, Modus 0600). Der Benutzer braucht Leserechte auf Dokumente; für Speicher und Zustand (`/api/status/`) muss er
Administrator sein, sonst sind genau diese Werte „nicht verfügbar“ und der Rest läuft weiter.

## Was es liefert

Ein Gerät je Server (Kennung aus der Basis-Adresse, bleibt beim Umbenennen gleich).

| In HomeSphere | Art | Quelle |
|---|---|---|
| **Dokumente**, **Posteingang** | Sensoren | `/api/statistics/` (`documents_total`, `documents_inbox`; ohne Posteingangs-Tag „nicht verfügbar“) |
| Zeichen gesamt, Dokumenttypen, Korrespondenten, Tags, Speicherpfade, aktuelle ASN | Sensoren (Diagnose) | `/api/statistics/` |
| **Speicher frei** (GB), **Speicher belegt** (%), Speicher gesamt (GB, Diagnose) | Sensoren | `/api/status/` |
| **Zustand** (`ok`/`warning`/`error`, Klartext de/en über `value_labels`) | Sensor | schlechtester Wert aus Datenbank, Redis, Celery, Suchindex, Klassifikator |
| Datenbank, Redis, Celery, Suchindex, Klassifikator | Sensoren (Diagnose) | `/api/status/` |
| **Aufgaben offen** (wartend, laufend, Wiederholung), **Aufgaben fehlgeschlagen** | Sensoren | `/api/tasks/?acknowledged=false` |
| Version | Sensor (Diagnose) | `/api/status/`, sonst Header `X-Version` |
| Neueste Version, **Update verfügbar** | Sensor (Diagnose), Binärsensor | `/api/remote_version/` (nur alle 6 Stunden; ist die Prüfung am Server aus, „nicht verfügbar“) |
| **Letztes Dokument**, **Letztes Dokument hinzugefügt** | Sensor, Zeitstempel | `/api/documents/?ordering=-added` |
| **Neues Dokument** | Ereignis | wie oben; Zustand `event: new_document`, `seq`, `id`, `title`, `added` |
| **Erreichbar** | Binärsensor (Verbindung) | Server antwortet |

Das Plugin fragt alle `poll_seconds` Sekunden ab (Standard 60, 15–3600, live änderbar in der Plugin-Konfiguration). Beim ersten Abruf nach dem Start wird
nur der Ausgangsstand gemerkt – das Ereignis „Neues Dokument“ feuert für Dokumente, die danach hinzukommen (höchstens die 25 neuesten je
Abfrage; Dokumente, die während eines Neustarts des Plugins hinzukamen, löst es nicht nachträglich aus). Ist der Server nicht erreichbar oder der Token
abgelehnt, sind die Werte „nicht verfügbar“ mit Grund; im Log steht pro Zustandswechsel eine Warnung. Ein abgelehnter Token wird nicht erneuert (das
Passwort ist ja nicht gespeichert): Server entfernen und neu hinzufügen.

Nicht abgebildet: die Dateityp-Verteilung (`document_file_type_counts`) und ein Auslösen von Aufgaben (z. B. Index neu aufbauen) – die Schnittstelle des
Plugins ist nur lesend.

## Grenzen

- Selbst signierte HTTPS-Zertifikate werden abgelehnt (TLS-Prüfung bleibt an); im lokalen Netz `http://` oder ein vertrauenswürdiges Zertifikat verwenden.
- Weiterleitungen werden nur befolgt, wenn Schema, Host und Port gleich bleiben, damit der Token nirgendwohin gelangt.
- Antworten sind auf 8 MiB, Anfragen auf 15 Sekunden begrenzt.
- Die Adresse wird vom Administrator vorgegeben und vom Plugin direkt kontaktiert (auch private Adressen) – die Aktionen sind deshalb nur für Administratoren.
- Nicht abgedeckt: Paperless-Instanzen mit erzwungener Zwei-Faktor-Anmeldung über Benutzername/Passwort – dann einen API-Token verwenden.

## Docker

Das Plugin braucht nur ausgehenden HTTP(S)-Zugriff auf den Paperless-Server, keine Geräteerkennung und kein Host-Netzwerk. Läuft HomeSphere in Docker, muss
der Server **aus dem Container** erreichbar sein (nicht `localhost`, sondern Hostname/IP oder ein gemeinsames Docker-Netz).

## Installation

In HomeSphere: Verwaltung → Erweiterungen → Plugins → **Von GitHub installieren**, Repository `Code-Sphere-Development/HSP-Paperless-ngx`. Pakete für
linux/amd64, linux/arm64 und darwin/arm64 baut der Release-Workflow bei einem Tag `v<Version>` (Version aus `plugin/plugin.yaml`).

## Entwicklung

```sh
make build                                  # plugin/plugin-paperless
go vet ./... && CGO_ENABLED=0 go test -race ./...
make check SMARTHOME=/pfad/zu/bin/smarthome # Manifest und Paket prüfen
make package SMARTHOME=/pfad/zu/bin/smarthome
```

Das SDK kommt über `go.work` aus einem lokalen HomeSphere-Checkout (`replace`, siehe `go.work`). Keine weiteren Abhängigkeiten als das SDK.

## Logo

Das Logo (`plugin/ui/logo.svg`) stammt von [Simple Icons](https://simpleicons.org) (CC0). Die Marke gehört ihrem jeweiligen Inhaber; die Nutzung des Logos bedeutet keine Verbindung zum Inhaber.
