# Design: Kollaborative Präsentationen (Slides) für etherpad-go

**Datum:** 2026-12-01
**Status:** Entwurf zur Umsetzung freigegeben
**Scope:** Dritter Dokumenttyp `slides` (Google-Slides-/PowerPoint-artig), auf dem Fundament der Tabellen (`sheet`).

---

## 1. Ziel

Mehrere Personen bearbeiten gleichzeitig eine Präsentation im Browser. Die Präsentation lässt sich als **pptx** exportieren und in einem **eigenen Textformat** speichern, das sich gut mit Git versionieren lässt (kleine, lesbare Diffs, Bilder als echte Dateien statt Base64).

### Festgelegt

| Dimension | Entscheidung |
|-----------|--------------|
| Editor | Frei wie Google Slides: Textfelder, Formen, Linien, Bilder frei platzieren, verschieben, skalieren, drehen, Ebenen; Folienlayouts als Startpunkt |
| Text-Kollaboration | **Zeichengenau** wie im Pad: jedes Textfeld (und die Sprechernotizen) ist ein attributierter Text, geändert durch Etherpad-Changesets |
| Struktur-Kollaboration | Ops in totaler Ordnung durch den Server; jede Eigenschaft ist ein eigenes Last-Writer-Wins-Register |
| Export | pptx (PresentationML, in Go geschrieben wie `lib/xlsx`) |
| Git | Eigenes Ordnerformat (`deck.yaml` + eine Markdown-Datei pro Folie + `assets/`), Import/Export über HTTP und ein Unterbefehl `etherpad-go slides pull/push` |
| Server als Git-Remote | Bewusst **nicht** in v1; das Format ist so gebaut, dass ein Remote später darauf aufsetzen kann |

### Bewusst nicht in v1

- pptx-**Import** (später; Export zuerst)
- Animationen, Übergänge, Videos, Diagramme, Tabellen auf Folien, Master-Folien zum Bearbeiten
- Serverseitiges Rendern (PDF/PNG) — Präsentieren und Drucken laufen im Browser

---

## 2. Integration (wie Sheets)

- **`DocumentType = "slides"`** am Pad: Rechte, Gruppen, Readonly-IDs, Autoren, Chat, Benutzerliste, Listing, Löschen kommen unverändert aus der Pad-Infrastruktur.
- Route **`/d/:pad`** (Deck), Export `/d/:pad/export.pptx`, Format `/d/:pad/export.zip` bzw. die API für `slides pull/push`.
- Gespeichert wird wie bei Tabellen: Snapshot in `doc_snapshot`, Op-Log (write-once pro Revision) in `doc_op`, beides über die Pad-ID. Die Tabellen hießen früher `sheet`/`sheet_op` und wurden umbenannt, weil sie jedes Op-Log-Dokument halten (ein Pad hat genau einen Dokumenttyp). Bilder kommen in eine eigene Tabelle `slides_asset` (inhaltsadressiert per SHA-256).
- Manager wie `lib/sheetdoc`: das gespeicherte Op-Log ist die Wahrheit, Caches werden vor jeder Nutzung auf den gespeicherten Stand gebracht; ist eine Revision schon vergeben, war eine andere Instanz schneller → rebase und erneut speichern. Damit läuft Slides im Cluster ohne Zusatzarbeit, und es gehen keine Änderungen verloren.

---

## 3. Datenmodell (`lib/slides`)

```
Deck
 ├─ Title, Width×Height (px; 16:9 = 1920×1080), Theme {Background, TextColor, Accent, Font}
 ├─ Pool              (Attribut-Pool aller Texte, wie beim Pad)
 └─ Slides[]          (geordnet)
     ├─ Id, Layout (blank|title|title-content|section), Background, Hidden
     ├─ Notes         (AText: Sprechernotizen)
     └─ Elements[]    (z-Reihenfolge, unterstes zuerst)
         ├─ Id, Type (text|shape|image|line), X, Y, W, H, Rot
         ├─ Shape, Fill, Stroke, StrokeWidth
         ├─ Text (AText), FontSize, Color, Font, Align, VAlign, Role (title|subtitle|body)
         └─ Asset (SHA-256), Alt
```

Text (Textfelder und Formen) ist ein `AText` mit abschließendem Zeilenumbruch, formatiert über den Deck-Pool (fett, kursiv, unterstrichen, durchgestrichen, Listen/Einrückung wie im Pad-Editor). Damit kann der Editor `ep-editor` aus den Webcomponents pro Textfeld wiederverwenden.

Alle Werte werden geprüft: IDs `[A-Za-z0-9_-]{1,64}`, Farben nur `#rgb`/`#rgba`/`#rrggbb`/`#rrggbbaa`/`transparent` (keine CSS-Injektion), Schriften aus einem engen Zeichensatz, Formen aus einer festen Liste, Zahlen endlich und begrenzt, Assets nur als SHA-256. Grenzen: 500 Folien, 500 Elemente pro Folie, 100 000 Zeichen pro Text.

---

## 4. Ops und Transformation

| Op | Wirkung |
|----|---------|
| `setDeck` | Titel, Größe, Theme (je Feld LWW) |
| `addSlide` / `deleteSlide` / `moveSlide` / `setSlide` | Folien; die letzte Folie wird nie gelöscht |
| `addElement` / `deleteElement` / `moveElement` / `setElement` | Elemente; `setElement` trägt nur die geänderten Felder (`ElementPatch`) |
| `text` | Changeset auf den Text eines Elements oder (ohne Element) auf die Notizen der Folie |

**Rebase (`Transform`)**: Strukturelle Ops brauchen nichts — die Reihenfolge entscheidet, Eigenschaften sind LWW pro Feld (gleichzeitig verschieben und umfärben bleibt beides), Indizes werden beim Anwenden begrenzt. Text-Ops auf denselben Text werden mit `changeset.Follow` zusammengeführt, genau wie im Pad. Wurde das Ziel gelöscht, wird die Op zur **Noop** (sie bleibt im Log, damit die Revisionen weiterzählen); sie bleibt Noop, auch wenn ein Rückgängig das Element mit derselben ID wieder anlegt.

**`Normalize`**: Eine Op, die nichts ändern würde (Ziel weg, Hinzufügen von Vorhandenem, Löschen der letzten Folie), wird vor dem Anwenden zur Noop. Andere Ops werden an ihr deshalb nicht verändert.

**Korrektheit**: Ein randomisierter Konvergenztest lässt mehrere Clients auf veralteten Ständen tippen, Elemente anlegen/löschen/verschieben; jedes getippte Zeichen in einem noch existierenden Feld muss überleben, und das Abspielen des Logs auf einem leeren Deck muss exakt den Server-Stand ergeben.

**Attribute**: Jede Op mit Text (`text`, `addSlide`, `addElement`) trägt die benutzten Attribute als `pool` mit, beim Absender in dessen Nummerierung. `Submit` verschiebt sie in den Deck-Pool (`Intern`, nur Attribute des Editors sind erlaubt) und speichert die Op mit den Deck-Nummern. Damit baut das Abspielen des Logs den Pool exakt nach — auch auf einer anderen Instanz —, und scheitert eine Op, wird der Pool zurückgesetzt. Der WebSocket-Handler prüft zusätzlich das Autor-Attribut eingefügten Texts gegen die Session.

---

## 5. Editor (Frontend)

- Links die Folienleiste (Miniaturen, Ziehen zum Umsortieren, Kontextmenü: neu, duplizieren, löschen, ausblenden), Mitte die Folie als skalierte Fläche, unten die Notizen, oben die Toolbar.
- Elemente auswählen, verschieben, skalieren (Griffe), drehen, mehrfach auswählen, Ebenen vor/zurück; Ausrichtungshilfen an Folienmitte und anderen Elementen.
- Textfelder: Anzeige statisch aus dem AText; Doppelklick öffnet `ep-editor` für dieses Feld mit eigenem Collab-Zustand (gesendet/ausstehend, Follow für eingehende Changesets — wie `collab_client`).
- Bilder: Hochladen (Ziehen, Einfügen, Datei), gespeichert als Asset; das Element verweist auf den Hash.
- Präsenz: welche Folie/welches Element andere gerade bearbeiten (Rahmen in Autorfarbe).
- Rückgängig/Wiederholen lokal über inverse Ops (Text: Changeset-Inverse).
- Präsentationsmodus (Vollbild, Tastatur, Referentenansicht mit Notizen).

---

## 6. Git-Format

Ein Ordner, deterministisch geschrieben (stabile Reihenfolge, gerundete Zahlen, LF):

```
deck.yaml
slides/
  01-s1.md
  02-k3f9.md
assets/
  3a7bd3e2…c1.png
```

`deck.yaml`:

```yaml
format: etherpad-slides/1
title: Quartalsbericht
size: [1920, 1080]
theme: {background: "#ffffff", textColor: "#1f2937", accent: "#2563eb", font: Inter}
slides: [s1, k3f9]
```

Eine Folie (`slides/01-s1.md`): YAML-Frontmatter mit den Elementen (ohne Text), danach je Textfeld ein Abschnitt in Markdown, adressiert über die Element-ID, zuletzt die Notizen:

```markdown
---
id: s1
layout: title
elements:
  - {id: title, type: text, x: 192, y: 324, w: 1536, h: 216, fontSize: 80, align: center, role: title}
  - {id: logo, type: image, x: 1700, y: 40, w: 160, h: 90, asset: 3a7bd3e2…c1.png, alt: Logo}
---

<!-- title -->
# Quartalsbericht **Q3**

<!-- notes -->
Begrüßung, dann direkt zu den Zahlen.
```

Markdown bildet die Text-Attribute ab: `**fett**`, `*kursiv*`, `~~durchgestrichen~~`, `<u>unterstrichen</u>`, Listen `- `/`1. ` mit Einrückung. Der Dateiname einer Folie beginnt mit ihrer Position, damit Git-Diffs und Dateimanager die Reihenfolge zeigen; maßgeblich ist die Liste in `deck.yaml`.

**Import** liest den Ordner (Upload als Ordner im Browser oder per `slides push`), vergleicht ihn mit dem aktuellen Stand und erzeugt **normale Ops** (Folien/Elemente hinzufügen, löschen, verschieben, Felder setzen; Texte als Changeset-Diff). Verglichen wird mit der Revision, aus der der Ordner geschrieben wurde (`etherpad.yaml`), nicht mit dem aktuellen Stand: sonst würde ein `push` zurückdrehen, was andere seit dem `pull` geändert haben. Wer gerade im Browser bearbeitet, sieht die Änderungen live; der Verlauf bleibt erhalten. `slides pull` schreibt den aktuellen Stand in einen Ordner — damit ist der Ablauf `pull` → `git commit` → bearbeiten → `push`, ohne Zips.

---

## 7. pptx-Export

PresentationML in Go: eine Folie pro Slide (versteckte als `show="0"`), Textfelder als `p:sp` mit `a:p`/`a:r` (Fett/Kursiv/…, Listen), Formen über `a:prstGeom`, Linien als `p:cxnSp`, Bilder als `p:pic` mit Medien im Paket, Notizen als Notizfolien. Px werden in EMU umgerechnet (1 px = 9525 EMU). Das Theme setzt Hintergrund, Schrift und Akzentfarbe.

---

## 8. KI-/MCP-Anbindung

Präsentationen bekommen eigene Werkzeuge im MCP-Server (`lib/api/mcp`), mit denselben Rechten und Token-Scopes wie die Pad-Werkzeuge (Lesen: `pad:read`, Ändern: `pad:write`, Anlegen: `pad:create`):

| Werkzeug | Wirkung |
|----------|---------|
| `list_pads` | listet auch Präsentationen (mit Typ), damit die KI sie findet |
| `read_deck` | gibt die Präsentation im Git-Format zurück (`deck.yaml` + Markdown pro Folie, Notizen inklusive) — für ein Sprachmodell gut lesbar |
| `create_deck` | legt eine Präsentation an, optional mit Titel und ersten Folien aus Markdown |
| `add_slide` | fügt eine Folie mit Layout, Titel, Inhalt (Markdown) und Notizen ein |
| `update_slide` | ändert Titel, Inhalt, Notizen oder Hintergrund einer Folie; Texte als Changeset-Diff, Formatierung und Autorschaft des Rests bleiben |
| `move_slide` / `delete_slide` | Reihenfolge, Löschen |
| `set_element` | verschiebt, skaliert, färbt ein Element |
| `read_chat` / `send_chat` | funktionieren für Präsentationen wie für Pads |

Alle Änderungen laufen als normale Ops über den Manager und werden an alle verbundenen Clients verteilt: Wer die Präsentation offen hat, sieht der KI live beim Bearbeiten zu, und alles landet im Verlauf. Die KI schreibt als eigener Autor (der Token-Inhaber), damit ihre Texte in der Autorfarbe erkennbar sind.

---

## 9. Umsetzungsschritte (je ein PR)

1. **Modell + Ops + Transformation** (`lib/slides`) mit Konvergenztests, diese Spec.
2. **Speicher + Echtzeit**: DB-Tabellen und Migration, Manager (Op-Log, Rebase, Cluster), Assets, WebSocket-Handler, Route `/d/:pad`, „Neue Präsentation" auf der Startseite.
3. **Editor**.
4. **Präsentieren + pptx-Export**.
5. **Git-Format**: Export/Import, `etherpad-go slides pull/push`.
6. **KI/MCP**: die Werkzeuge aus Abschnitt 8.
