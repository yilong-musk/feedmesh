# feedmesh

[![CI](https://github.com/yilong-musk/feedmesh/actions/workflows/ci.yml/badge.svg)](https://github.com/yilong-musk/feedmesh/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Deutsch | [English](README.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Português](README.pt.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

Führt Inhalte mehrerer Plattformen zu RSS zusammen — selbst gehostet, ein statisches Binary, keine Drittabhängigkeiten (in `go.mod` steht kein einziges `require`), standardmäßig nur auf `127.0.0.1`. Die unterstützten Plattformen stehen unten und im Detail in [docs/PLATFORMS.md](docs/PLATFORMS.md); neue Plattformen kommen als Provider dazu.

## Unterstützte Plattformen

| Plattform&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp; | Inhalt | RSS | JSON |
|---|---|---|---|
| <img src="docs/assets/apple.png" width="18" height="18" align="absmiddle" alt="Apple Podcasts">&nbsp;Apple&nbsp;Podcasts | Folgen einer Sendung | `/rss/apple/{id}` | `/api/v1/apple?id=` |
| <img src="docs/assets/apple.png" width="18" height="18" align="absmiddle" alt="Apple Podcasts">&nbsp;Apple&nbsp;Podcasts | Top-Sendungen | `/rss/apple/top` | `/api/v1/apple?chart=top&country=` |
| <img src="docs/assets/artificialanalysis.png" width="18" height="18" align="absmiddle" alt="Artificial Analysis">&nbsp;Artificial&nbsp;Analysis | KI-Ranglisten und tägliche Rangänderungen | `/rss/artificialanalysis/{board}` | `/api/v1/artificialanalysis` |
| <img src="docs/assets/bilibili.png" width="18" height="18" align="absmiddle" alt="Bilibili">&nbsp;Bilibili | Videos eines Creators | `/rss/bilibili/{mid}` | `/api/v1/bilibili?user=` |
| <img src="docs/assets/douban.png" width="18" height="18" align="absmiddle" alt="Douban">&nbsp;Douban | Rezensionen / Kommentare | `/rss/douban/{movie\|book\|music}/{id}` | `/api/v1/douban?kind=&id=&type=` |
| <img src="docs/assets/douyin.png" width="18" height="18" align="absmiddle" alt="Douyin">&nbsp;Douyin | Videos eines Creators | `/rss/douyin/{sec_uid}` | `/api/v1/douyin?user=` |
| <img src="docs/assets/f1.png" width="18" height="18" align="absmiddle" alt="F1">&nbsp;F1 | News / Ergebnisse / WM-Stände / Kalender | `/rss/f1/news`, `/rss/f1/results`, `/rss/f1/standings`, `/rss/f1/calendar` | `/api/v1/f1?feed=` |
| <img src="docs/assets/github.png" width="18" height="18" align="absmiddle" alt="GitHub">&nbsp;GitHub | Trending-Repositories | `/rss/github/trending`, `/rss/github/trending/{period}` | `/api/v1/github?feed=trending&period=&language=` |
| <img src="docs/assets/github.png" width="18" height="18" align="absmiddle" alt="GitHub">&nbsp;GitHub | Neue / aufsteigende Repositories | `/rss/github/new`, `/rss/github/rising` | `/api/v1/github?feed=new\|rising` |
| <img src="docs/assets/github.png" width="18" height="18" align="absmiddle" alt="GitHub">&nbsp;GitHub | Releases | `/rss/github/{owner}/{repo}/releases` | `/api/v1/github?feed=releases&owner=&repo=` |
| <img src="docs/assets/github.png" width="18" height="18" align="absmiddle" alt="GitHub">&nbsp;GitHub | Commits | `/rss/github/{owner}/{repo}/commits`, `/rss/github/{owner}/{repo}/commits/{ref}` | `/api/v1/github?feed=commits&owner=&repo=&ref=` |
| <img src="docs/assets/github.png" width="18" height="18" align="absmiddle" alt="GitHub">&nbsp;GitHub | Nutzeraktivität | `/rss/github/{user}` | `/api/v1/github?feed=activity&user=` |
| <img src="docs/assets/imdb.png" width="18" height="18" align="absmiddle" alt="IMDb">&nbsp;IMDb | Bewertungsänderungen | `/rss/imdb/{tconst}`, `/rss/imdb/search/{query}` | `/api/v1/imdb?tconst=&q=` |
| <img src="docs/assets/letterboxd.png" width="18" height="18" align="absmiddle" alt="Letterboxd">&nbsp;Letterboxd | Rezensionen / Sichtungen / Listen / Community-Bewertungen | `/rss/letterboxd/{user}`, `/rss/letterboxd/film/{slug}`, `?filter=review\|watch\|list` | `/api/v1/letterboxd?user=&filter=`, `?film=` |
| <img src="docs/assets/linuxdo.png" width="18" height="18" align="absmiddle" alt="LINUX DO">&nbsp;LINUX&nbsp;DO | Forenthemen (neu / top / heiß / Kategorie / Tag) | `/rss/linuxdo`, `/rss/linuxdo/top`, `/rss/linuxdo/hot`, `/rss/linuxdo/c/{slug}/{id}`, `/rss/linuxdo/tag/{tag}` | `/api/v1/linuxdo?feed=` |
| <img src="docs/assets/metacritic.png" width="18" height="18" align="absmiddle" alt="Metacritic">&nbsp;Metacritic | Titel-Rezensionen | `/rss/metacritic/{movie\|game\|show}/{slug}` | `/api/v1/metacritic?type=&slug=&reviews=` |
| <img src="docs/assets/onlyfans.png" width="18" height="18" align="absmiddle" alt="OnlyFans">&nbsp;OnlyFans | Textbeiträge | `/rss/onlyfans/{user}` | `/api/v1/onlyfans?user=` |
| <img src="docs/assets/pinterest.png" width="18" height="18" align="absmiddle" alt="Pinterest">&nbsp;Pinterest | Pins eines Profils oder Boards | `/rss/pinterest/{user}`, `/rss/pinterest/{user}/{board}` | `/api/v1/pinterest?user=&board=` |
| <img src="docs/assets/polymarket.png" width="18" height="18" align="absmiddle" alt="Polymarket">&nbsp;Polymarket | Neue oder trendende Ereignisse | `/rss/polymarket/new`, `/rss/polymarket/hot` | `/api/v1/polymarket?feed=new\|hot` |
| <img src="docs/assets/polymarket.png" width="18" height="18" align="absmiddle" alt="Polymarket">&nbsp;Polymarket | Quoten eines Ereignisses | `/rss/polymarket/event/{slug}` | `/api/v1/polymarket?feed=event&slug=` |
| <img src="docs/assets/polymarket.png" width="18" height="18" align="absmiddle" alt="Polymarket">&nbsp;Polymarket | Wallet-Aktivität | `/rss/polymarket/user/{address}` | `/api/v1/polymarket?feed=user&address=` |
| <img src="docs/assets/pornhub.png" width="18" height="18" align="absmiddle" alt="Pornhub">&nbsp;Pornhub | Model-Videos | `/rss/pornhub/{model}` | `/api/v1/pornhub?model=` |
| <img src="docs/assets/producthunt.png" width="18" height="18" align="absmiddle" alt="Product Hunt">&nbsp;Product&nbsp;Hunt | Neue Produkte / Kategorien / Rangliste von gestern (via Hunted.Space) / Wochen-, Monats- und Jahresranglisten (nur offiziell, sofern verfügbar) | `/rss/producthunt`, `/rss/producthunt/{category}`, `/rss/producthunt/yesterday`, `/rss/producthunt/{weekly\|monthly\|yearly}` | `/api/v1/producthunt` |
| <img src="docs/assets/reddit.png" width="18" height="18" align="absmiddle" alt="Reddit">&nbsp;Reddit | Subreddit-Liste | `/rss/reddit/{sub}` | `/api/v1/reddit?sub=` |
| <img src="docs/assets/rottentomatoes.png" width="18" height="18" align="absmiddle" alt="Rotten Tomatoes">&nbsp;Rotten&nbsp;Tomatoes | Punkte-Änderungen | `/rss/rottentomatoes/{movie\|tv}/{slug}` | `/api/v1/rottentomatoes?type=&slug=` |
| <img src="docs/assets/smzdm.png" width="18" height="18" align="absmiddle" alt="SMZDM">&nbsp;SMZDM | Ausgewählte Angebote | `/rss/smzdm` | `/api/v1/smzdm` |
| <img src="docs/assets/smzdm.png" width="18" height="18" align="absmiddle" alt="SMZDM">&nbsp;SMZDM | Community-Artikel | `/rss/smzdm/post` | `/api/v1/smzdm?channel=post` |
| <img src="docs/assets/smzdm.png" width="18" height="18" align="absmiddle" alt="SMZDM">&nbsp;SMZDM | Angebote aus dem Ausland | `/rss/smzdm/haitao` | `/api/v1/smzdm?channel=haitao` |
| <img src="docs/assets/smzdm.png" width="18" height="18" align="absmiddle" alt="SMZDM">&nbsp;SMZDM | Gute Preise nach Kategorie | `/rss/smzdm/fenlei/{slug}` | `/api/v1/smzdm?channel=fenlei&slug=` |
| <img src="docs/assets/sspai.png" width="18" height="18" align="absmiddle" alt="sspai">&nbsp;sspai | Neueste Artikel | `/rss/sspai` | `/api/v1/sspai` |
| <img src="docs/assets/steam.png" width="18" height="18" align="absmiddle" alt="Steam">&nbsp;Steam | News / Angebote / Spielerzahlen | `/rss/steam/news/{appid}` | `/api/v1/steam?feed=&appid=` |
| <img src="docs/assets/telegram.png" width="18" height="18" align="absmiddle" alt="Telegram">&nbsp;Telegram | Beiträge eines öffentlichen Kanals | `/rss/telegram/{channel}` | `/api/v1/telegram?channel=` |
| <img src="docs/assets/threads.png" width="18" height="18" align="absmiddle" alt="Threads">&nbsp;Threads | Nutzerbeiträge | `/rss/threads/{user}` | `/api/v1/threads?user=` |
| <img src="docs/assets/tiktok.png" width="18" height="18" align="absmiddle" alt="TikTok">&nbsp;TikTok | Videos eines Creators | `/rss/tiktok/{handle}` | `/api/v1/tiktok?user=` |
| <img src="docs/assets/trumpstruth.png" width="18" height="18" align="absmiddle" alt="Trump's Truth">&nbsp;Trump's&nbsp;Truth | Neueste Beiträge | `/rss/trumpstruth` | `/api/v1/trumpstruth` |
| <img src="docs/assets/v2ex.png" width="18" height="18" align="absmiddle" alt="V2EX">&nbsp;V2EX | Neueste Themen | `/rss/v2ex` | `/api/v1/v2ex?section=latest` |
| <img src="docs/assets/v2ex.png" width="18" height="18" align="absmiddle" alt="V2EX">&nbsp;V2EX | Beliebte Themen | `/rss/v2ex/hot` | `/api/v1/v2ex?section=hot` |
| <img src="docs/assets/weibo.png" width="18" height="18" align="absmiddle" alt="Weibo">&nbsp;Weibo | Timeline eines Kontos | `/rss/user/{uid}`, `/rss/domain/{name}` | `/api/v1/feed?uid=` |
| <img src="docs/assets/weibo.png" width="18" height="18" align="absmiddle" alt="Weibo">&nbsp;Weibo | Echtzeit-Trendsuche | `/rss/hot` | `/api/v1/hot` |
| <img src="docs/assets/x.png" width="18" height="18" align="absmiddle" alt="X">&nbsp;X | Timeline eines Kontos | `/rss/x/{handle}` | `/api/v1/x?handle=` |
| <img src="docs/assets/xiaoyuzhou.png" width="18" height="18" align="absmiddle" alt="Xiaoyuzhou">&nbsp;Xiaoyuzhou | Folgen einer Sendung | `/rss/xiaoyuzhou/{id}` | `/api/v1/xiaoyuzhou?id=` |
| <img src="docs/assets/youtube.png" width="18" height="18" align="absmiddle" alt="YouTube">&nbsp;YouTube | Kanal-Uploads | `/rss/youtube/{handle\|id}` | `/api/v1/youtube?ref=` |

Parameter, Datenquellen und Grenzen stehen in **[docs/PLATFORMS.md](docs/PLATFORMS.md)**.

## Funktionen

- **Vollständiges RSS**: HTML-Text, Bilder (echte Maße plus Lazy Loading), Repost-Zitate, Linkkarten, Langtext in voller Länge; `content:encoded` und Media RSS im selben Dokument, mit `enclosure` für Weibo-Videos.
- **Schonend zu den Upstreams**: Platten-Cache, der sich an `limit` anpasst (eine kleine Anfrage schneidet einen breiteren Cache nicht ab) und single-flight; Weibo bleibt bei Parallelität 1, Cookies werden bei 418/403 erneuert, anhaltende Fehler öffnen einen 10-Minuten-Breaker.
- **Zwei Sichten**: RSS für Reader, JSON für Skripte und Agents (eine Zeile pro Antwort).
- **Ein Binary**: statisch gelinkt (CGO aus), 9,3 MB (stripped), rund 13 MB resident, nach dem ersten Upstream-Read etwa 17 MB.

## Installation

Statische Binaries für Linux, macOS und Windows (amd64/arm64) sowie Debian/RPM-Pakete
hängen an jedem [Release](https://github.com/yilong-musk/feedmesh/releases); Archive gegen
`checksums.txt` prüfen. Mit einer Go-Toolchain (1.27+) liegt das Hauptpaket in
`cmd/feedmesh`, der Installationspfad enthält es also:

```bash
go install github.com/yilong-musk/feedmesh/cmd/feedmesh@latest
```

### Homebrew

```bash
brew install --cask yilong-musk/tap/feedmesh
brew upgrade --cask feedmesh
```

Das Cask veröffentlicht die Release-Pipeline nach [yilong-musk/homebrew-tap](https://github.com/yilong-musk/homebrew-tap). Es installiert das vorgebaute macOS- oder Linux-Binary und entfernt das Quarantine-Attribut (die Archive sind nicht notarisiert).

### Docker

```bash
docker run -d --name feedmesh -p 127.0.0.1:3000:3000 \
  -v feedmesh-data:/data ghcr.io/yilong-musk/feedmesh:latest
```

Zu jedem Release gibt es Images für `linux/amd64` und `linux/arm64`. Sie laufen als Nicht-Root und halten den Cache im Volume `/data`. Jeder Provider funktioniert außer Douyin, dessen Reader Chromium braucht (`FEEDMESH_CHROME`).

## Schnellstart

Go 1.27.3 oder neuer ist nötig (die statische Analyse braucht eine gepatchte 1.27-Toolchain).

```bash
git clone https://github.com/yilong-musk/feedmesh.git
cd feedmesh

make check        # go vet + go test + gofmt
make install      # installiert nach ~/.local/bin/feedmesh
feedmesh serve --listen 127.0.0.1:3000
```

Ausprobieren:

```bash
curl -s 'http://127.0.0.1:3000/rss/hot?limit=5'
curl -s 'http://127.0.0.1:3000/rss/v2ex/hot?limit=5'
curl -s 'http://127.0.0.1:3000/rss/tiktok/nasa?limit=5'
curl -s 'http://127.0.0.1:3000/rss/bilibili/946974?limit=5'
curl -s 'http://127.0.0.1:3000/rss/telegram/sspai?limit=5'
curl -s 'http://127.0.0.1:3000/rss/apple/1200361736?limit=5'
curl -s 'http://127.0.0.1:3000/rss/xiaoyuzhou/6021f949a789fca4eff4492c?limit=5'
curl -s 'http://127.0.0.1:3000/rss/trumpstruth?limit=5'
curl -s 'http://127.0.0.1:3000/rss/threads/zuck?limit=5'
curl -s 'http://127.0.0.1:3000/rss/onlyfans/sports?limit=5'
curl -s 'http://127.0.0.1:3000/rss/linuxdo?limit=5'
curl -s 'http://127.0.0.1:3000/rss/f1/results?limit=5'
curl -s 'http://127.0.0.1:3000/healthz' | jq
```

### systemd (User-Unit)

```bash
mkdir -p ~/.config/systemd/user
cp deploy/feedmesh.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now feedmesh
loginctl enable-linger "$USER"     # läuft weiter ohne aktive Anmeldung
```

Die Unit nutzt systemds `%h`- / `%C`-Ersetzung für Home- und Cache-Verzeichnis, ein Benutzername muss also nicht eingesetzt werden. `ExecStart` anpassen, wenn das Binary woanders liegt.

## CLI

| Befehl | Wirkung |
|---|---|
| `serve --listen <addr>` | Startet den HTTP-Server; optional `--token` / `--rate-limit` |
| `fetch <uid\|domain>` | Gibt die Timeline eines Weibo-Kontos aus (RSS; `--json` druckt eine JSON-Zeile) |
| `doctor [--uid <uid>]` | Prüft visitor, getIndex und statuses der Reihe nach |
| `doctor --x-handle <handle>` | Prüft den X-Instanzpool und jeden Spiegel für einen Handle |
| `cache stat` | Anzahl und Größe der Cache-Einträge |
| `cache purge --all` | Entfernt jeden feedmesh-Cache-Eintrag |
| `cache purge --uid <uid>` | Entfernt profile/timeline/domain/feed/Langtext eines Kontos |
| `cache purge --handle <handle>` | Entfernt die Timeline-Einträge eines X-Handles |
| `--dry-run` | Nur melden, nichts löschen |

Globale Flags: `--json`, `--quiet`, `--timeout`, `--cache-dir`, `--refresh`. `--timeout` ist standardmäßig 9 s für Weibo, 15 s für sspai/V2EX/SMZDM/Reddit/Pinterest/Polymarket, 20 s für X/YouTube, 30 s für TikTok, 40 s für Bilibili, 45 s für Douyin (ein kalter Browser braucht etwa eine halbe Minute), 15 s für Telegram, Xiaoyuzhou und Trump's Truth, 20 s für Threads, 20 s für Pornhub, 15 s für GitHub/Letterboxd/Metacritic/Rotten Tomatoes/IMDb/Douban/Steam/F1/OnlyFans, 20 s für LINUX DO und 20 s für Apple Podcasts; ein gesetzter Wert überschreibt jeden Provider, ein einzelner X-Versuch dauert aber nie länger als 25 s. stdout trägt nur Daten, stderr nur JSON-Logzeilen.

## Dokumentation

Englisch ist die maßgebliche Fassung; diese Seite ist die deutsche Übersetzung.

- **[API](docs/API.md)**: Endpunkte, Parameter, JSON-Formen, Fehlercodes, RSS-Ausgabedetails, Cache-TTLs
- **[Plattformen](docs/PLATFORMS.md)**: Regeln und Grenzen je Quelle, plus die Schritte zum Hinzufügen eines Providers
- **[Architektur und Betrieb](docs/ARCHITECTURE.md)**: Cache-Implementierung, Upstream-Politik, Sicherheit und Datenschutz, Aufbau, Fehlersuche, Entwicklungsbefehle
- **[English](README.md)**: englische Fassung, einzige maßgebliche Quelle (diese Seite ist die deutsche Übersetzung)

## License

[MIT](LICENSE)
