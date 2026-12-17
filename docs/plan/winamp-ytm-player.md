# Plan: from the PoC to a full YouTube Music player with classic `.wsz` skins

Status: active execution plan. Phases 0, 1, 2, 3A, 3.5 cleanup, 3B, 4
(complete classic skin system), 5 (full player UX and persistence), 6A (EQ DSP),
6B (spectrum/oscilloscope visualizer), 6C (shade mode, double-size `D` button,
and `region.txt` masks in a borderless window), 6E (Linux MPRIS2 D-Bus media controls and gapless playback), the `.cur` cursors of 6D, and 6F (Discord Rich Presence) are complete, and
`v0.1.0` / `v0.1.1` / `v0.2.0` / `v0.3.0` / `v0.3.1` have shipped; the remaining optional Phase 6 chunk (6D skin browser) and remaining Phase 7 hardening (skin corpus follow-ups, README troubleshooting/known limitations) remain. This document is
the single source of truth for architecture, status, and upcoming milestones.

Last updated: 2026-12-17.

## 1. Where the project is today

Phases 1–6C (partial) turned the PoC into a multi-track, catalog-backed, fully
skinned desktop player with clear architectural seams, pure-Go YouTube Music
InnerTube (`WEB_REMIX`) and `yt-dlp` catalog backends, classic main, playlist,
and equalizer chrome (including WindowShade mode), versioned `config.json`
persistence, live 10-band biquad EQ DSP, and a `viscolor.txt`-styled
spectrum/oscilloscope visualizer. A 4-track code quality & architecture refactor
further eliminated concurrency hazards, hardened `yt-dlp`/InnerTube/artwork/store
boundaries, unified queue/panel/drag/dialog abstractions, reduced `Draw()` skip
cost to ~20 ns (0 allocs), and decomposed every large file (`game.go`,
`browser.go`, `controller.go`, `ytmusic`) below 1,000 lines.

Implemented and covered by tests:

- `cmd/ytm-wmp` is wiring only: `-url`, `-skin`, `-catalog`, `-query`,
  `-playlist`, `-autoplay`, `-mpris`, `-discord`, `-version`, `-debug`, dependency checks (`deps.CheckPath`),
  `config.json` cold-start restore (with `playback.WithInitialState` and `audio.NewDynamicOpener`),
  signal handling, 15s `-playlist` timeout, skin/catalog/artwork wiring, and `ebiten.RunGame`.
- `cmd/ytmctl` provides a debug CLI for `search`, `track`, `playlist`, `radio`,
  and `artwork` with `-catalog ytmusic|ytdlp` (resolving cold-cache artwork via
  `catalog.Catalog` or `model.DefaultThumbnailURL`).
- Ebitengine v2.10.5 opens the docked/stacked Winamp rack (`Main 275x116` or
  `14px` shade, toggleable `EQ 275x116` or `14px` shade, toggleable
  `Playlist/Browser 275x232` or `14px` shade) scaled in `0.10x` increments from
  `1.0x` to `2.0x` (plus `D` / `Ctrl+D` double-size toggle).
- `internal/model` owns shared domain types (`Track`, `StreamInfo`) and pure
  YouTube ID helpers (`VideoID`, `IsVideoID`, `NormalizeTrackID`,
  `DefaultThumbnailURL`).
- `internal/deps` performs `yt-dlp` / `ffmpeg` discovery and version checks,
  supporting both `PATH` lookup and custom user-configured binary paths
  (`CheckPath`).
- `internal/catalog` defines the `Catalog` interface, `RadioProvider`,
  `TabCatalog` (`SONGS`/`PLAYLST`/`ALBUMS`/`ARTISTS` + collection detail
  browsing), `IsPlaylistTarget` (playlist URLs/IDs plus YTM `/browse/...`,
  `VL...`, `MPREb_...`, and `RDCLAK5uy_...` targets), and a debounced,
  generation-tagged async `Searcher` (including direct single-track resolution
  via `Catalog.Track` for pasted YouTube watch URLs and `yt:` / `ytdlp:` prefix
  routing to the regular YouTube `yt-dlp` fallback catalog);
  `internal/catalog/ytmusic` implements pure-Go YouTube Music InnerTube
  `WEB_REMIX` (`search`, `next`, `browse`, tab search, collection/artist detail,
  plus unauthenticated `RDAMVM...` Up Next radio via `catalog.RadioProvider`)
  with response byte caps and search/track/radio TTL caches;
  `internal/catalog/ytdlp` implements `yt-dlp -J` search, track metadata, and
  playlist extraction with stdout caps and search/track caches.
- `internal/artwork` fetches, decodes (JPEG/PNG/WebP), resizes (64x64 list and
  300x300 now-playing), and caches thumbnails on disk and in an in-memory LRU,
  with disk cache `Stats`, `PruneDisk`, and `ClearDisk` management.
- `internal/store` implements versioned (`CurrentVersion = 1`) atomic
  `config.json` persistence (`Migrate`, `Sanitize`, `SanitizeScale`),
  `TrackRef` queue serialization (stripping signed URLs), `WindowState`
  visibility/shade state, `DebouncedSaver` (`500 ms` + flush on close), and
  `AtomicWriteFile`.
- `internal/skin` loads `.wsz`, `.zip`, `fs.FS`, or a directory of loose BMPs
  plus `pledit.txt` and `viscolor.txt`. It normalizes case, backslashes, and
  nested paths, rejects modern `skin.xml` skins, caps per-asset/total bytes,
  total pixels, and ZIP entries, handles 32-bit all-zero-alpha BMPs, provides
  the complete Webamp `skinSprites.ts` sprite table (including `eq_ex.bmp` and
  main/playlist/EQ shade sprites), slider-frame rects, and `text.bmp` glyph
  lookup, and is fuzzed via `FuzzSkinOpen`.
- `internal/ui/skinview` uploads each sheet once (and releases GPU textures via
  `View.Deallocate()` on skin reload/shutdown) and caches `SubImage` textures,
  28-frame volume/balance/EQ slider strips (tolerating partial slider sheets,
  missing `balance.bmp` via `volume.bmp` fallback, and optional slider thumbs),
  `EQ_GRAPH_LINE_COLORS`, `text.bmp` bitmap glyphs, `pledit.txt` styles, and
  `viscolor.txt` palettes. Slim 4-5px `posbar.bmp` sheets are drawn at their own
  height, and EQ sliders or the presets button cropped out of `eqmain.bmp` are
  left out (`View.Omitted`). Other missing or truncated sprites become labelled
  magenta placeholders.
- `internal/m3u` parses and formats `#EXTM3U` playlists of YouTube URLs/IDs.
- `internal/mpris` implements a pure-Go Linux MPRIS2 D-Bus server
  (`org.mpris.MediaPlayer2.ytm_wmp`, falling back to `.instance<pid>`) wired
  to `playback.Controller.Subscribe()`, exposing root/player methods
  (`Play`, `Pause`, `PlayPause`, `Stop`, `Next`, `Previous`, `Seek`,
  `SetPosition`, `OpenUri`, `Quit`), dynamic `Position` and metadata/artwork
  properties, writable `LoopStatus`/`Shuffle`/`Volume`, and `PropertiesChanged`
  / `Seeked` signals (`-mpris`, enabled by default, degrading gracefully when
  no session bus is available).
- `internal/discord` mirrors the playing track to Discord Rich Presence through
  the desktop client's local IPC socket (stdlib only, off by default because
  it publishes listening activity). The Settings switch persists as `discord`
  in `config.json` and calls the non-blocking `Presence.SetEnabled`; an explicit
  `-discord` flag overrides it, like `-autoplay`. Like `internal/mpris` it only reads
  `Controller.Subscribe()`/`Snapshot()`. It sends on track, seek and play/pause
  changes at most every 4 s (Discord allows 5 updates per 20 s), keeps the old
  track while the next one resolves, clears the presence when playback is not
  running, and looks for a Discord client every 15 s while there is something
  to show.
- `internal/ui` implements the docked/stacked Winamp rack (`Main 275x116`,
  toggleable `EQ 275x116`, toggleable `Playlist/Browser 275x232`) with discrete
  OS window resizes on `EQ`/`PL`/shade/scale changes, WindowShade `14px`
  collapsed bars for Main/EQ/Playlist, clutter-bar `D` double-size toggle
  (`1X` <-> `2X` / `Ctrl+D`), active/inactive titlebars, main window bitmap
  marquee/time digits/volume/balance/seek/shuffle/repeat/EQ/PL controls, a
  live `viscolor.txt` spectrum analyzer & oscilloscope (`vis.go`, click to cycle
  Spectrum -> Oscilloscope -> Off), a main-window skin picker button (`SK` to
  the right of `REP`, or `Change skin...` in the main window's right-click
  context menu, next to `Exit`) that opens the OS file dialog (`zenity`/`yad`/
  `qarma`/`kdialog`) and hot-reloads `.wsz`/`.zip` skins off the UI thread, skinned
  `pledit.bmp` playlist editor (virtualized rows, click/Ctrl-click/Shift-click
  selection, drag-and-drop single/multi-track reordering with edge auto-scroll,
  double-click play, scrollbar/wheel, `ADD`/`REM`/`SEL`/`MISC`/
  `LIST` popup menus, M3U import/export), skinned `eqmain.bmp` equalizer
  (preamp + 10 bands wired live to `audio.EQReader`, response graph, presets,
  atomic `eq.json` persistence), `browserPanel` catalog search/tabs
  (`SONGS`/`PLAYLST`/`ALBUMS`/`ARTISTS`/`QUEUE`, with drag-and-drop track
  reordering in the `QUEUE` tab), detail drill-down (`<BACK`),
  right-click/direct collection queueing, `ALL->Q` append, artwork preview,
  caret/IME `textField`, clipboard paste (`Ctrl+V` / `Super+V` / `Shift+Insert`
  / middle- or right-click), `Esc` to close catalog/modals/toasts, dismissible
  toasts with missing-dependency alerts, in-app Settings panel (`SET`/`F2`),
  and an `F1` debug overlay (FPS/TPS, playback state, queue/pos, volume,
  shuffle/repeat/autoplay, track ID, skin name, missing sprite count, cursor,
  and hit/sprite rects), plus CPU/GPU optimizations: `SetScreenClearedEveryFrame(false)`
  dirty-state skip-draw, single-texture `76x16` visualizer rasterization at
  60 Hz focused / 30 Hz unfocused with `VisSeq`-gated FFT (skipped when minimized or shaded), cached TTF
  text metrics and offscreen Playlist/EQ/Browser panel caches, throttled OS window
  focus/minimized polling, and zero-alloc `Update()`.
- `internal/playback` runs the Phase 2 actor (`Controller`), state machine,
  queue (history, shuffle bag, repeat off/one/all, `RemoveIndices`, `MoveTrack`,
  `MoveTracks`, `SortQueue`), request-generation tracking, seek-by-reopen
  (`baseOffset + sink.Position()`), zero-copy read-only `Snapshot.Queue`, URL
  prefetching, optional `RadioProvider` queue-end autoplay (with pre-EOF radio +
  stream URL prefetching), gapless track transitions (`gapless.go`, ADR 0004),
  and error taxonomy (`ErrToolMissing`,
  `ErrStaleStream`, `ErrFFmpeg`, `ErrNetwork`, `ErrUnavailable`, `ErrCanceled`).
- `internal/audio` runs ffmpeg with `f32le`, stereo, 48 kHz PCM (returning
  clean `io.EOF` on pipe teardown), logs `first_pcm_ms`, pipes through
  `EQReader` (10-band peaking biquad EQ + preamp with flat bypass and compacted
  active-band processing) and `VisTapReader` (copy-based `VisRing` with sequence
  tracking + 1024-pt Hann FFT `ComputeSpectrum` with precomputed bit-reversal,
  twiddle, and log-bin tables), and exposes `SetVolume`/`Volume`/`Position`/
  `SetBufferSize`/`SetEQ`/`ReadVisSamples`/`VisSeq` on `EbitenSink`.
- `internal/ttlcache` provides a stdlib-only generic thread-safe TTL cache with optional capacity cap, and `internal/executil` provides a stdlib-only bounded subprocess runner, default timeouts, `%w` error wrapping, and HTTP URL query redaction.
- `internal/ytdlp` resolves stream URLs (`yt-dlp -g`) via `executil` and caches them for five hours in `ttlcache` keyed by video ID; a zero-frame stream is treated as stale and retried once with a fresh URL.
- Shutdown cancels the playback actor, waits for all worker goroutines and
  ffmpeg processes, flushes `config.json` / `eq.json`, deallocates cached GPU
  textures, and closes the audio sink. Natural EOF waits for a normal ffmpeg exit
  instead of killing in the EOF window.
- `assets/dev-skin/` contains original BMPs at classic dimensions (including
  Phase 4 sheets and Phase 6C `eq_ex.bmp` / shade / clutter-bar sprites). No
  external skin art is committed.

What is still missing:

- Remaining optional Phase 6 fidelity chunk: skin browser (6D).
- Remaining Phase 7 hardening: the two skin corpus follow-ups in section 11 and
  README troubleshooting/known limitations (`v0.1.0`, `v0.1.1`, `v0.2.0`, `v0.3.0`, and `v0.3.1` releases, Linux
  CI, packaging, and CPU/GPU/audio profiling and optimization are complete).

Keep the good parts: process cancellation, the stale-URL retry, the PCM pipe,
and the short time-to-first-audio. Do not rewrite them into a framework.

## 2. Definition of "full player" (v1)

This is already a large v1. Do not add to it without cutting something else.

- [x] Search YouTube Music (`yt-dlp` in 3A; InnerTube `WEB_REMIX` in 3B) or paste
      a watch/playlist URL (M3U import/export landed in Phase 4).
- [x] Queue with play, pause, stop, next, previous, seek, volume, shuffle, repeat.
- [x] Metadata, duration, and artwork for the current track.
- [x] Classic `.wsz` main window, playlist, and equalizer chrome.
- [x] Working skinned controls and playlist interaction.
- [x] Persist skin, volume, queue, playlists, and window positions.
- [x] Recover from expired URLs, network failures, and missing tools with
      actionable errors.
- [x] Run on Linux.

Explicitly out of scope for v1:

- Windows and macOS compilation/support (Linux only).

- Modern `.wal` skins (XML + Maki). Detect and reject with a clear message.
- AVS/MilkDrop, video, minibrowser, CD ripping, device sync.
- True multiple OS windows. Ebitengine owns one window; use internal windows.
- Account login/library sync. Public catalog first.
- EQ DSP, spectrum analyzer, shade/double-size/region masks. These are
  independently shippable Phase 6 chunks, not v1 blockers (6A EQ DSP, 6B
  spectrum/oscilloscope, and 6C shade/double-size/region masks have now shipped).

## 3. Decisions and trade-offs

| ID | Decision | Recommendation | Trade-off / why |
|----|----------|----------------|-----------------|
| D1 | Audio backend | `ebiten/v2/audio` with `f32le` from ffmpeg; context on the first `Update` tick; `Pause` for pause, `PauseAndStopReading` for teardown | One audio device/event loop. The Phase 1 spike passed; `beep`/`oto` direct use is gone. Risk now is teardown ordering, handled in section 7.3. |
| D2 | Window model | One OS window containing draggable internal windows | Ebitengine creates one window per process. True Winamp multi-window behavior needs a second UI stack; not worth it for v1. |
| D3 | Catalog source | `yt-dlp` first; optional InnerTube `WEB_REMIX` behind the same interface | yt-dlp owns signature/format churn. InnerTube gives true YTM results but is fragile and adds auth/API work. |
| D4 | Skin parser | Pure Go in `internal/skin`, no Ebitengine imports | Testable/fuzzable with `image.Image`, rects, and strings. UI uploads decoded sheets to the GPU once. |
| D5 | UI model | Immediate-mode hit testing over a small window list | Winamp widgets are fixed sprites with a few states. A retained UI framework is over-engineering. |
| D6 | Concurrency | Playback actor + commands/events + atomic snapshot | One goroutine owns playback state. UI never touches the player or the queue. |
| D7 | Persistence | Versioned JSON, atomic temp+rename | Config/queue are small. SQLite is overkill. Write on debounce and on exit. |
| D8 | Tool distribution | Require system `yt-dlp` and `ffmpeg`; check at startup | Bundling/auto-updating external tools adds size and supply-chain work. Show actionable install/update messages. |
| D9 | Text | Bitmap `text.bmp` for chrome; embedded TTF fallback for non-ASCII | Classic skins have no Unicode. Search/playlist titles do. Use bitmap for classic look, TTF where needed. |
| D10 | Artwork cache | Files on disk by video ID; in-memory LRU of decoded images | Simple, inspectable, no database. Fetch/decode off the UI goroutine. |

Phases 1–5 implemented all of D1–D10: D1 (`ebiten/v2/audio`), D2 (refined in
ADR 0002 to the docked/stacked Winamp rack in Phase 4B), D3 (both `yt-dlp` and
pure-Go InnerTube `WEB_REMIX` behind `catalog.Catalog`, selectable via
`-catalog`), D4, D5, D6 (recorded in ADR 0003), D7 (`internal/store` atomic
JSON persistence), D8, D9 (`text.bmp` + TTF fallback), and D10.

### Deliberately not doing

- A generic UI framework or plugin system.
- A custom decoder for every BMP bit depth before the corpus proves it is needed.
- InnerTube authentication/cookies until the public player is solid.
- SQLite, an ORM, a dependency-injection container, or a message bus.
- Gapless playback in v1 (shipped afterwards in Phase 6E; EQ DSP and
  spectrum/oscilloscope visualizers were subsequently shipped in Phase 6A–6B).
- Heavy Go GUI/toolkit dependencies for clipboard or file dialogs (clipboard
  paste and the skin picker shell out to native OS utilities in
  `internal/ui/clipboard.go` and `internal/ui/skinpicker.go`).

## 4. Target architecture

```text
cmd/ytm-wmp/main.go          flags, dependency checks, config restore, skin load, wiring, RunGame
cmd/ytmctl/main.go           debug CLI (search, track, playlist, radio, artwork)
internal/ui/                 Ebitengine Game, input, layout, main/EQ/vis/playlist/browser/settings/toasts
internal/ui/skinview/        one-time sheet upload + SubImage/slider/glyph cache + Deallocate
internal/skin/               pure .wsz/.zip/fs.FS/dir loader, sprite table, pledit/viscolor, fuzzing
internal/playback/           actor Controller, queue, state machine, gapless transitions, radio autoplay, error taxonomy
internal/audio/              ffmpeg f32le Source, 10-band EQReader, VisRing/VisTapReader/FFT, EbitenSink
internal/ytdlp/              yt-dlp -g stream resolver, bounded ExecRunner, 5h URL cache
internal/model/              Track, StreamInfo, VideoID, IsVideoID, NormalizeTrackID, DefaultThumbnailURL
internal/deps/               yt-dlp/ffmpeg discovery and version checks (PATH + custom paths)
internal/catalog/            Catalog, RadioProvider, TabCatalog interfaces, IsPlaylistTarget, Searcher
internal/catalog/ytdlp/      yt-dlp -J catalog implementation and caches
internal/catalog/ytmusic/    pure-Go InnerTube WEB_REMIX catalog, radio, and tab/detail implementation
internal/artwork/            thumbnail fetch/decode/resize/disk+LRU cache/prune+stats/placeholder
internal/store/              versioned atomic config.json, TrackRef queue, debounced saver
internal/m3u/                #EXTM3U parser and formatter for YouTube URLs/IDs
internal/winshape/           X11 SHAPE outline and skin mouse cursors for the window (no-op elsewhere)
internal/mpris/              pure-Go Linux MPRIS2 D-Bus server (org.mpris.MediaPlayer2)
internal/discord/            Discord Rich Presence client (local IPC socket, opt-in)
assets/dev-skin/             original loose BMPs; no copyrighted skins
tools/designlint/            stdlib-only linter for the design decisions in this plan and the ADRs
docs/adr/                    short decision records (0001-0006)
```

`internal/app` and `internal/ui/screens` were sketched early on, but keeping
`Game` and panel files (`playlist.go`, `eq.go`, `vis.go`, `browser.go`,
`settings.go`, `toast.go`) directly in `internal/ui` kept the docked rack and
shared widget state simple without an extra routing layer.

Dependency direction is one-way:

```text
main -> ui, playback, catalog, artwork, ytdlp, deps, skin, store, m3u
ui -> skinview -> skin + ebiten
ui -> playback, catalog, artwork, model, store, m3u (never ytdlp)
playback -> audio, model (never ui, catalog, or ytdlp)
catalog -> model (never ebiten, ui, playback, or ytdlp)
artwork -> store (AtomicWriteFile), x/image (never ebiten, ui, or playback)
store -> model (never ebiten, ui, playback, or ytdlp)
m3u -> model (never ebiten, ui, playback, or ytdlp)
ytdlp -> model (never audio)
skin must not import ebiten
```

`tools/designlint` enforces this list, the rules under "Runtime flow", and the
alternatives rejected in the ADRs. Run it with `make lint`; `-rules` lists each
rule with the section it comes from.

The `StreamInfo` seam and ID-parsing seam are resolved in `internal/model`:
`StreamInfo` (`audio.StreamInfo` alias) and `VideoID` / `IsVideoID` /
`NormalizeTrackID` / `DefaultThumbnailURL` live in `internal/model`, so
`internal/ytdlp`, `internal/catalog`, `internal/playback`, and `internal/ui`
never cross-import one another.

`skin` works with `image.Image`, `image.Rectangle`, strings, and structs. That is
what makes it unit-testable and fuzzable without a graphics context.

### Runtime flow

```text
Ebitengine Update (60 TPS)
  ├─ first tick: audio.Init + skinview.New + UI TTF face init
  ├─ drain events/tasks          playback events, async skin loads, settings results, toast expiry
  ├─ refresh Game.snap           single Controller.Snapshot() read per tick
  ├─ updateBrowser               search results, enrichments, queue enrich, lazy modal art, artwork drain
  ├─ pointer.Update              transport, shade bars, sliders, EQ, playlist, browser/settings, toasts
  ├─ textinput / keys / vis      IME search input, shortcuts, post-EQ visualizer FFT/scope update
  └─ debounced persistence       maybeSaveEQ (eq.json) + maybeSaveConfig (config.json)

Ebitengine Draw
  └─ main/EQ/playlist or shade bars + visualizer + browser/settings + toasts + F1 debug overlay
     (pure; no I/O or texture creation)
```

Rules:

- Never call `yt-dlp`, `ffmpeg`, HTTP, disk I/O, or `ebiten.NewImageFromImage`
  inside `Draw()`. Playback, catalog search, metadata enrichment, and artwork
  fetch/decode run on background goroutines; GPU texture uploads and audio
  context initialization happen inside `Update()`.
- Only the `playback.Controller` actor goroutine mutates playback and queue
  state.
- Tag every async operation with a generation/request ID; drop stale results
  (implemented in both `playback.Controller` and `catalog.Searcher`).
- The UI reads an immutable `playback.Snapshot` (`Queue` shared read-only) and
  never calls audio playback methods directly (only `AudioLifecycle.Init`/
  `Close` on lifecycle boundaries).

### Playback state machine

Implemented in `internal/playback` (`state.go` `transitionTable` and
`controller.go`):

```text
Idle -> Resolving -> Playing <-> Paused
          |             |
          |             +-> Seeking -> Playing
          +-> Error     |
                        +-> Ended -> (next track) Resolving
```

- `Stop` kills the source and resets position to zero, keeping the selected
  track. `Pause` keeps the source and buffered audio for instant resume.
- A seek is a new source and a new `audio.Player`, never `SetPosition` on a
  non-seeker pipe.
- Auto-advance happens when the source reports EOF and the player exits
  cleanly.

## 5. Key interfaces

Implemented signatures:

```go
// internal/model (implemented)
type Track struct {
    ID           string // Normalized YouTube video ID when extractable
    Title        string
    Artist       string
    Album        string
    Duration     time.Duration
    ThumbnailURL string
}

type StreamInfo struct {
    URL       string
    ExpiresAt time.Time
}

func VideoID(target string) string
func IsVideoID(s string) bool
func NormalizeTrackID(target string) string
func DefaultThumbnailURL(idOrURL string) string

// internal/audio (implemented)
type Source interface {
    io.ReadCloser
    Err() error
    Frames() int64
    Done() <-chan struct{} // EOF, read error, or close
}

type Opener interface {
    Open(ctx context.Context, streamURL string, offset time.Duration) (Source, error)
}

// internal/playback (implemented)
type Snapshot struct {
    State     State
    Track     model.Track
    Position  time.Duration
    Duration  time.Duration
    Volume    float64
    Queue     []model.Track // Read-only shared slice; never mutated by callers
    Index     int
    Shuffle   bool
    Repeat    RepeatMode
    Autoplay  bool
    LastError string
}

type Controller struct { /* actor goroutine, queue, atomic.Pointer[snapshotState] */ }

func NewController(resolver Resolver, opener Opener, sink Sink, opts ...Option) *Controller
func (c *Controller) Commands() chan<- Command
func (c *Controller) Send(cmd Command) bool
func (c *Controller) Events() <-chan Event
func (c *Controller) Snapshot() Snapshot // lock-free atomic read
func (c *Controller) Done() <-chan struct{}
func (c *Controller) Run(ctx context.Context)

// internal/catalog (implemented)
type Catalog interface {
    Search(ctx context.Context, query string, limit int) ([]model.Track, error)
    Playlist(ctx context.Context, idOrURL string) ([]model.Track, error)
    Track(ctx context.Context, id string) (model.Track, error)
}

type RadioProvider interface {
    Related(ctx context.Context, trackID string) ([]model.Track, error)
}

type TabCatalog interface {
    SupportedTabs() []SearchTab
    SearchCollections(ctx context.Context, tab SearchTab, query string, limit int) ([]Collection, error)
    BrowseCollection(ctx context.Context, col Collection) (CollectionDetail, error)
}

type Searcher struct { /* debounced, generation-tagged async search */ }

func IsPlaylistTarget(input string) bool
func NewSearcher(cat Catalog, opts ...SearcherOption) *Searcher
func (s *Searcher) SetQuery(query string) uint64
func (s *Searcher) Submit(query string) uint64
func (s *Searcher) Results() <-chan SearchResult
func (s *Searcher) Close()

// internal/artwork (implemented)
type Bundle struct {
    VideoID    string
    List       image.Image // 64x64
    NowPlaying image.Image // 300x300
}

type Cache struct { /* disk cache + in-memory LRU + single-flight dedup */ }

func NewCache(opts ...Option) *Cache
func (c *Cache) LookupMemory(videoID string) (Bundle, bool)
func (c *Cache) Get(ctx context.Context, videoID, thumbnailURL string) (Bundle, error)
func (c *Cache) Stats() (DiskStats, error)
func (c *Cache) PruneDisk(maxBytes int64) error
func (c *Cache) ClearDisk() error
func Placeholder(size int) image.Image

// internal/skin (implemented)
type Sprite struct {
    Sheet string          // "main.bmp", "cbuttons.bmp", ...
    Src   image.Rectangle // source rect in the sheet
}

type Skin struct { /* sheets + playlistStyle + visColors + warnings */ }

func Open(path string) (*Skin, error)
func OpenBytes(data []byte) (*Skin, error)
func OpenFS(fsys fs.FS) (*Skin, error)
func (s *Skin) Lookup(name string) (image.Image, image.Rectangle, bool)
func (s *Skin) Sheet(name string) (image.Image, bool)
func (s *Skin) SheetNames() []string
func (s *Skin) PlaylistStyle() PlaylistStyle
func (s *Skin) VisColors() [24]color.RGBA
func (s *Skin) Warnings() []string
```

Commands/events are sealed types (`Play`, `PlayIndex`, `Pause`, `Resume`,
`Stop`, `Next`, `Prev`, `Seek`, `SetVolume`, `SetQueue`, `Enqueue`,
`RemoveIndices`, `MoveTrack`, `SortQueue`, `UpdateTrack`, `SetShuffle`,
`SetRepeat`, `SetAutoplay`; `StateChanged`, `TrackChanged`, `QueueChanged`,
`VolumeChanged`, `PlaybackError`).

## 6. `.wsz` parser design

A `.wsz` is a ZIP with classic Winamp assets. The practical spec is "what
Winamp 2.x and Webamp accept", so build against a corpus and Webamp's sprite
table, not blog posts.

### 6.1 Loading pipeline

Implemented in Phases 1 and 4 (plus `eq_ex.bmp` in 6C):

1. Accept `.wsz`, `.zip`, `fs.FS` (`OpenFS`), raw bytes (`OpenBytes`), or a
   directory of loose files. The file extension is not trusted; files are
   opened as ZIP.
2. Read assets through hard limits: 8 MiB per asset, 32 MiB total bytes,
   16M total decoded pixels, 256 assets, 1024 ZIP entries, and 4096px max image
   side. Never extract to disk; loose files are read through `io.LimitReader`.
3. Build an index of lowercase basenames. Normalize `\` to `/`, ignore
   `__MACOSX/`, `.DS_Store`, and `Thumbs.db`. Duplicate basenames return a clear
   error.
4. Detect `skin.xml` and return `ErrModernSkin` with a clear message.
5. Decode BMPs eagerly and deterministically. `main.bmp` is required. Optional
   sheets (`cbuttons.bmp`, `titlebar.bmp`, `shufrep.bmp`, `posbar.bmp`,
   `volume.bmp`, `balance.bmp`, `playpaus.bmp`, `monoster.bmp`, `numbers.bmp`,
   `nums_ex.bmp`, `text.bmp`, `pledit.bmp`, `eqmain.bmp`, `eq_ex.bmp`) that are
   missing or fail to decode become warnings and placeholders (with `balance.bmp`
   falling back to `volume.bmp` when omitted, and partial slider strips or
   missing thumbs tolerated gracefully).
6. Parse `pledit.txt` (INI-like colors/font) and `viscolor.txt` (24 RGB lines)
   with classic Winamp defaults when absent or malformed.
7. Build sprites from the canonical Webamp sprite table. Validate every rect
   against its sheet; a missing or truncated sheet yields a placeholder, not a
   panic.
8. Return a `Skin` with decoded sheets, `PlaylistStyle`, `VisColors`, and
   warnings, plus one visibility mask per window outlined by `region.txt`
   and one cursor per area from the classic `.cur` files. Those two are cosmetic:
   a damaged or repeated copy never rejects the skin.

### 6.2 BMP handling

- `golang.org/x/image/bmp` supports 8, 24, and 32 bpp directly.
- For 32-bit BMPs, if the entire alpha channel is zero, force alpha to opaque.
  Many classic skins store alpha as zero and expect opaque pixels. This is
  implemented for both RGBA and NRGBA decodes.
- If the corpus contains 1/4/16-bpp BMPs, add a small fallback decoder then.
  Do not write it speculatively. A broken optional sheet already falls back to a
  placeholder; a broken `main.bmp` fails with the asset name.
- `image.DecodeConfig` runs first and enforces per-image and total pixel budgets
  before allocation.
- Errors wrap the asset name; `ErrModernSkin` is a named sentinel while broken
  optional BMPs emit warnings and fall back to placeholders.

### 6.3 Sprite table and text

- Phase 4 ported Webamp's `skinSprites.ts` sprite table (MIT attribution) and
  `FONT_LOOKUP` into `internal/skin/sprites.go`, with tests keeping every rect
  inside its sheet and validating `assets/dev-skin/`. Phase 6C added `eq_ex.bmp`
  and main/playlist/EQ shade + clutter-bar sprites.
- `text.bmp` is a 5x6 glyph grid (31 columns x 3 rows) covering lowercase,
  digits, punctuation, and `Å Ö Ä ? *`; non-ASCII/unsupported runes fall back
  to an embedded TTF in the UI.
- `numbers.bmp`/`nums_ex.bmp` digits are 9x13 (`nums_ex.bmp` preferred when
  present, including minus sign support for remaining-time display).
- Volume, balance, and EQ backgrounds are 28-frame multi-frame strips
  (`VolumeFrameRect`, `BalanceFrameRect`, `EQSliderFrameRect`), pre-sliced in
  `internal/ui/skinview` with bounds intersection for partial slider sheets.
- Playlist colors and current-track highlight come from `pledit.txt` with
  readable classic defaults.

### 6.4 Security and robustness

- Implemented: per-asset and total byte caps, total pixel cap, asset/ZIP-entry
  caps, image dimension caps, symlink-root resolution, and duplicate-name
  rejection. ZIP traversal paths are rejected. Nothing is extracted to disk.
- Never trust names for filesystem access; read only through the archive or
  directory walk.
- Per-asset validation: a missing/broken optional sheet must not block the main
  window. Implemented via warnings and placeholders.
- Implemented: `FuzzSkinOpen` (`internal/skin/fuzz_test.go`) fuzzes `OpenBytes`
  with arbitrary ZIP/BMP input so malformed skins never panic or allocate
  unbounded memory.
- Original dev skin lives in `assets/dev-skin/` for first run. Do not commit
  copyrighted Winamp skins; keep local test skins in a gitignored `skins/`
  directory.

## 7. Audio and playback design

### 7.1 Ebitengine audio constraints

Verified against Ebitengine v2.10.5:

- `audio.NewContext(sampleRate)` creates the single process-wide context. A
  second call panics. Phase 1 creates it on the first `Update` tick, which the
  spike verified; calling it before `RunGame` is also valid but not what this
  codebase does. If a context already exists at 48 kHz, reuse it; a different
  rate is a startup error.
- One context has one sample rate. Use 48 kHz and let ffmpeg resample.
- `ctx.NewPlayerF32(src)` expects 32-bit float little-endian, stereo, 48 kHz
  PCM. Prefer it over `NewPlayer` (16-bit).
- The source must not be shared between players. A player does not close its
  source; closing remains our responsibility.
- `Player.Pause()` is the pause primitive: it stops the clock but keeps the
  source and buffer alive. It does not stop the underlying reader from reading.
- `Player.PauseAndStopReading()` (v2.10+) stops reads and blocks until an
  in-flight read finishes. It is the stop/teardown primitive, not the normal
  pause control.
- `Player.Close()` is deprecated as of v2.10; do not use it.
- A player is seekable only if its source is `io.Seeker`. A pipe is not.
  `SetPosition` on a non-seeker panics. Never seek this source; recreate the
  ffmpeg pipeline.
- `Player.Position()` is the audio clock. Phase 2 uses it for the UI; do not
  trust wall-clock time alone.
- Natural EOF and cancellation are different: after EOF, wait for ffmpeg to
  exit normally; only cancellation/stop kills it.

### 7.2 ffmpeg pipeline

```text
yt-dlp --get-url -f bestaudio/best --no-playlist <videoID>
  -> URL cache (key: videoID, TTL 5h)
  -> ffmpeg -nostdin -loglevel error
            -reconnect 1 -reconnect_streamed 1 -reconnect_delay_max 5
            [-ss <offset>] -i <url>
            -vn -f f32le -ac 2 -ar 48000 -
  -> Source (reader + process handle + bounded stderr ring)
  -> ctx.NewPlayerF32(source)
```

- `-ss` before `-i` for fast seek. If accuracy is poor, move it after `-i` and
  accept slower seeks.
- Keep `-reconnect*` before `-i`; they are HTTP protocol options.
- Never pass a shell string. Queries and titles contain spaces, quotes, and `&`.
- Bound ffmpeg stderr; log it only when the exit is unexpected.
- `cmd.Wait` must run after the read loop has drained stdout. Use a read-loop
  done channel; otherwise `Wait` can close the pipe under the reader.

### 7.3 Teardown order (the critical part)

Implemented in Phase 1:

1. On cancel or stop: close the source (close stdout, kill ffmpeg if EOF has not
   been seen), then `PauseAndStopReading`, then wait for the read loop and
   process. Closing first is what unblocks a read stalled on the network.
2. On natural EOF: do not kill. Wait up to two seconds for a normal exit, reap
   the process, and treat a kill after that timeout as teardown rather than a
   playback failure. A non-zero exit code is still reported.
3. `Game.Close` cancels the context, waits for the playback goroutine, flushes
   debounced `config.json`/`eq.json` savers, deallocates GPU textures, and
   closes the sink. No new ffmpeg process can start after the sink is closed.
4. A seek discards the player and creates a new pipeline (implemented in Phase 2).
5. On pipe teardown, `ffmpeg.go` returns `io.EOF` rather than `os.ErrClosed`.

For pause, the source, process, and connection are kept alive via `Player.Pause()`
for instant resume, while `PauseAndStopReading` is reserved for stop/teardown so
it cannot block the UI thread. Phase 6A–6B insert `audio.EQReader` and
`audio.VisTapReader` in the reader chain inside `EbitenSink.Play` between
`audio.Source` and `ctx.NewPlayerF32`.

### 7.4 Seek, EOF, and recovery

All implemented in Phase 2 (`internal/playback`):

- EOF: implemented. The source records `io.EOF` and closes `Done()`; the actor
  stops reading, lets the player drain its buffer, tears down cleanly, and runs
  `AutoAdvance()`.
- Gapless: implemented (`maybePreload`). `15s` before the end the next source is
  opened, prerolled, and armed on the `audio.Chain` the player reads from; the
  actor advances when the splice becomes audible. See ADR 0004.
- Stale URL: implemented. If the source produced zero frames (`ErrNoAudio`),
  invalidate the cache entry via `Resolver.Forget` and retry once with a fresh
  URL.
- Seek: implemented (`cmdSeek`). Cancels the active pipeline, creates a new
  source at `offset`, sets `baseOffset = offset`, and transitions through
  `StateSeeking` -> `StatePlaying`.
- Position shown to the user = `baseOffset + sink.Position()` (clamped to
  `Duration`).
- Prefetch: implemented (`maybePrefetch` ticks within `30s` of end of track
  and resolves the next track's URL; audio is opened later by the preload).
- Error taxonomy: implemented (`ErrToolMissing`, `ErrStaleStream`, `ErrFFmpeg`,
  `ErrNetwork`, `ErrUnavailable`, and `ErrCanceled`, each mapped to a
  user-facing message via `ClassifyError`).

## 8. UI design

### 8.1 SkinView

Implemented in Phase 1 and extended in Phases 4–6:

- Upload each decoded sheet to `*ebiten.Image` once on the first `Update` tick
  (or after an async skin-picker reload), after the graphics context exists.
  `NewImageFromImage` never runs per frame. Release prior GPU textures via
  `View.Deallocate()` on reload and shutdown.
- Cache `sheet.SubImage(rect)` results per sprite name, precompute all known
  sprites, 28-frame slider strips (`volFrames`, `balFrames`, `eqFrames`),
  `EQ_GRAPH_LINE_COLORS`, `text.bmp` glyphs, `pledit.txt` styles, and
  `viscolor.txt` palettes when the view is built.
- Check every source rect against the uploaded sheet before `SubImage` (with
  `balance.bmp` falling back to `volume.bmp`, partial slider backgrounds and
  seek bar sprites intersected to sheet bounds, optional slider thumbs skipped
  if absent, and EQ controls skipped when `eqmain.bmp` ends above them).
  Otherwise missing/invalid rects become labelled magenta placeholders created
  once in `skinview.New`, not during `Draw`.
- Draw at integer coordinates with `FilterNearest`.

### 8.2 Immediate-mode widgets

All classic and browser widget primitives are implemented in `internal/ui`:

- **Buttons & toggles:** normal/pressed sprites and 2-/4-state toggles
  (`SHUF`, `REP`, `EQ`, `PL`, `ON`, `AUTO`, `D` double-size, shade buttons).
  Clicks fire on release inside the widget; presses capture the widget;
  dragging out cancels. Hot/active IDs are tracked; a press first observed
  outside a widget does not click it.
- **Sliders & scrollbars:** horizontal seek/volume/balance/mini-shade sliders
  and vertical EQ band/preamp sliders + playlist scrollbar with drag capture and
  mouse wheel support.
- **Lists, menus, toasts & text fields:** virtualized playlist/browser rows
  (click, `Ctrl+Click`, `Shift+Click`, double-click, right-click), `pledit`
  popup menus (`ADD`/`REM`/`SEL`/`MISC`/`LIST`), dismissible toasts, and a
  caret/IME-aware `textField` (`exp/textinput.Composer`).

Use stable IDs (e.g. `"main.volume"`, `"eq.band.0"`, `"playlist.row.0"`),
hot/active state, and press/release semantics without a retained widget tree.

### 8.3 Windows

- **Implemented:** docked/stacked Winamp rack (`Main 275x116`, toggleable `EQ
  275x116`, toggleable `Playlist/Browser 275x232`) inside one OS window,
  resizing the OS window only on discrete `EQ` / `PL` / shade / scale changes
  rather than continuously during mouse drags (see ADR 0002).
- **Implemented (Phase 6C partial):** WindowShade mode (`14px` collapsed bars
  via the shade button or titlebar double-click) for Main (mini transport,
  clock, mini seek), EQ (`eq_ex.bmp` + fallback volume/balance sliders), and
  Playlist (`pledit.bmp` shade bar + track/duration), persisted in `config.json`,
  plus the clutter-bar `D` double-size toggle (`1X` <-> `2X`, also `Ctrl+D`).
  Arbitrary floating drags remain deferred.
- **Implemented (Phase 6C):** borderless OS window dragged by the skin title
  bars (`-borderless`, default on) and `region.txt` outlines for Main and EQ,
  applied to the X11 window by `internal/winshape` (ADR 0005).
- **Implemented (Phase 6D partial):** the skin's `.cur` mouse cursors for Main,
  EQ, Playlist, and their shade modes (`internal/ui/cursor.go`), set on the X11
  window by `internal/winshape` (ADR 0006).
- **Playlist (`internal/ui/playlist.go`):** uses `pledit.bmp` frames for
  top/bottom/scrollbar and `pledit.txt` colors; virtualizes rows;
  click/shift-click/ctrl-click; double-click to play; wheel and scrollbar; popup
  menus + M3U import/export.
- **EQ (`internal/ui/eq.go`):** renders `eqmain.bmp` chrome, 10 bands + preamp,
  and response graph; wired live to `audio.EQReader` (Phase 6A) and persisted
  atomically to `eq.json`.
- **Visualizer (`internal/ui/vis.go`):** renders `viscolor.txt`-styled 19-bar
  spectrum analyzer (with falling peaks) and oscilloscope inside
  `MainVisBounds` (`24, 43, 100, 59`); click to cycle Spectrum -> Oscilloscope
  -> Off (Phase 6B).
- **Browser/Settings (`internal/ui/browser.go`, `settings.go`):** `browserPanel`
  with `SONGS`/`PLAYLST`/`ALBUMS`/`ARTISTS`/`QUEUE` tabs, collection detail
  drill-down (`<BACK`), caret/IME search input, artwork preview modal, and
  in-app Settings panel (`SET` / `F2`).
- **Implemented:** `F1` debug overlay with FPS/TPS, playback state, `eq`/`pl`
  visibility, queue index/len, position/duration, volume, shuffle/repeat/autoplay,
  track ID, skin name, missing-sprite count (`miss=%d`), cursor/hot/active IDs,
  sprite destination rects (cyan), and widget hit areas (magenta). Missing
  sprites are labelled on the canvas.

### 8.4 Text and scale

- **Implemented:** bitmap `text.bmp` font for main-window marquee/time/shade
  chrome and ASCII playlist/title rendering, with embedded TTF fallback
  (`initUITextFace`) for non-ASCII/browser/settings text.
- **Implemented:** marquee scrolling clips to `MainMarqueeBounds` and scrolls
  only when text exceeds the clip width, without per-frame offscreen image
  allocations.
- **Implemented:** logical coordinates stay fixed at 1x (`275` px wide); display
  scale is configurable in `0.10x` increments from `1.0x` to `2.0x` in Settings
  (plus `1X` <-> `2X` toggle via main clutter-bar `D` / `Ctrl+D`) and applied at
  the window/draw boundary (`ScaledWindowSize`).

## 9. Catalog, search, and artwork

Implemented in Phase 3A behind `catalog.Catalog`, `catalog.Searcher`, and
`artwork.Cache`; Phase 3B adds a pure-Go InnerTube `WEB_REMIX` implementation.

### 9.1 yt-dlp catalog (3A — done)

- Search: `yt-dlp -J --flat-playlist --playlist-end N "ytsearchN:<query>"`.
- Track metadata: `yt-dlp -J --no-playlist <videoID>`.
- Playlist: `yt-dlp -J --flat-playlist --playlist-end 100 <url>`.
- Parses permissively into `model.Track` without leaking yt-dlp JSON outside
  `internal/catalog/ytdlp`.
- Keyed and cached by normalized video ID (`model.VideoID`).
- Bounded stdout (`DefaultMaxStdoutBytes = 16 MiB`) and stderr (`64 KiB`).
- Debounced, generation-tagged `catalog.Searcher` (`DefaultDebounce = 275ms`);
  `Enter` submits immediately and cancels prior requests.
- In-memory TTL caches for search (`10m`) and track metadata (`1h`).

### 9.2 InnerTube `WEB_REMIX` catalog (3B — done, extended in 4–5)

- Package `internal/catalog/ytmusic` implements `catalog.Catalog` (`Search`,
  `Track`, `Playlist`), `catalog.RadioProvider` (`Related` via unauthenticated
  `RDAMVM...` Up Next seeds), and `catalog.TabCatalog` (`SONGS`, `PLAYLST`,
  `ALBUMS`, `ARTISTS`, plus playlist/album/artist detail browsing) via pure-Go
  HTTP POST requests to YouTube Music InnerTube endpoints
  (`https://music.youtube.com/youtubei/v1/search`, `next`, `browse`) using the
  `WEB_REMIX` client context, `DefaultMaxResponseBytes` (`16 MiB`), `10m`
  search TTL cache, and `1h` track metadata cache.
- Handles `VL...` / `PL...` / `OLAK5uy_...` / `MPREb_...` / `RDCLAK5uy_...`
  playlists and albums (inheriting album header metadata/artwork when track rows
  omit them and falling back to `/next` when `/browse` yields no items).
- Keeps `internal/ytdlp` (`yt-dlp -g`) as the stream URL resolver so signature and
  cipher churn remain isolated in `yt-dlp`, with `yt:` / `ytdlp:` prefix
  routing to `catalog/ytdlp` for videos outside YouTube Music.
- Added `-catalog ytmusic|ytdlp` (default `ytmusic`) in both `cmd/ytm-wmp` and
  `cmd/ytmctl`.
- No account/auth/cookies in v1.
- Tested offline against recorded `WEB_REMIX` JSON response fixtures in
  `internal/catalog/ytmusic/testdata/`, with live InnerTube tests gated behind
  `YTM_LIVE=1` / `YTM_WMP_LIVE_TEST=1`.

### 9.3 Artwork (3A — done, cache management added in 5)

- Picks thumbnail closest to `360px` (preferring non-WebP on ties), falling back
  to `model.DefaultThumbnailURL`; fetches with a `10s` timeout and
  `github.com/rroy-ar/ytm-wmp/0.1` User-Agent.
- Decodes JPEG, PNG, and WebP (`golang.org/x/image/webp`).
- Resizes to list (`64x64`) and now-playing (`300x300`) sizes with
  `golang.org/x/image/draw` (`ApproxBiLinear`), plus `artwork.Placeholder`.
- Caches original bytes atomically on disk by video ID (`os.UserCacheDir()/ytm-wmp/artwork`,
  configurable via `CacheDir`) and decoded `Bundle`s in a 64-entry in-memory
  LRU with single-flight dedup. Supports `Stats`, `PruneDisk(maxBytes)` (run
  at startup when `CacheMaxMB > 0` and from Settings), and `ClearDisk`.
- Never fetches, decodes, or allocates GPU textures inside `Draw()`; `64x64`
  textures upload inside `Update()`, `300x300` textures upload lazily when the
  modal opens, and evicted/closed textures call `Deallocate()`.

## 10. Persistence

Implemented in Phase 5 (`internal/store`) and extended with `Shaded` in Phase 6C:

```go
type WindowState struct {
    Visible bool
    Shaded  bool
    X       int
    Y       int
}

type Config struct {
    Version       int
    Skin          string
    Volume        float64
    Balance       float64
    Scale         float64 // [1.0, 2.0] rounded to 0.10 increments
    BufferMs      int
    CacheDir      string
    CacheMaxMB    int
    Windows       map[string]WindowState
    BrowserMode   bool
    TimeRemaining bool
    Queue         []TrackRef
    QueueIndex    int
    Shuffle       bool
    Repeat        string
    Autoplay      bool
    CrossfadeSec  int // 0-12, default 0
    LastSearch    string
    ToolPaths     ToolPaths
}
```

- Location: `os.UserConfigDir()/ytm-wmp/config.json` (plus `eq.json` and
  `playlist.m3u` in the same directory); cache/artwork under
  `os.UserCacheDir()/ytm-wmp/`.
- Atomic write: `store.AtomicWriteFile` writes to a temp file in the same
  directory, `Sync`, `Close`, and `Rename` (with Windows replace fallback).
  Reused by `config.json`, `eq.json`, and `playlist.m3u` saves.
- Debounced writes (`500 ms` via `store.DebouncedSaver`) and immediate flush on
  `Game.Close()`. Never writes per frame.
- `TrackRef` stores normalized video IDs and display metadata, stripping signed
  stream URLs (`googlevideo.com`) and never storing cookies.
- Schema versioned (`CurrentVersion = 1`) with `Migrate` + `Sanitize` /
  `SanitizeScale` (clamping volume/balance/scale/buffer/queue index and
  rejecting future versions).

## 11. Open work

Phases 0-5, 6A, 6B, 6C, 6E, and 6F are complete. What remains:

- Skin browser and skin folder scanning (6D, optional).
- Skin corpus follow-ups:
  - `SFCommandSkin.wsz` holds two merged skins whose names differ only in case,
    so the duplicate-basename rule (section 6.1) rejects it.
  - `Minim_Eyes.wsz` has an RLE8 `balance.bmp`, which `x/image/bmp` cannot
    decode; it falls back to `volume.bmp`.
- README troubleshooting/known limitations.

## 12. Risks and mitigations

| Risk | Impact | Mitigation |
|------|--------|------------|
| Ebitengine audio + live pipe teardown deadlocks/races | High | Phase 1 spike passed; close/kill the source before `PauseAndStopReading`; natural EOF waits for exit; fake-process + live shutdown tests; `-race` |
| `PauseAndStopReading` blocks on a stalled read | High | Close/kill ffmpeg first; close the pipe; two-second EOF reap timeout; verified by `TestEbitenSinkCancelUnblocksStalledReader` |
| Paused session holds ffmpeg and the network connection | Medium | Deliberate for instant resume (kept in Phase 2+) |
| YouTube/yt-dlp changes break playback | High | Cache by video ID; one stale retry; version check; clear update message; keep catalog/resolver boundaries |
| InnerTube API fragility | High | Public yt-dlp path first; wrap third-party clients; yt-dlp fallback for streams |
| Skin incompatibility / BMP bit depths | Medium | Webamp sprite table; corpus-driven fallbacks; per-asset warnings/placeholders; fuzz loader |
| Alpha quirks in 32-bit BMPs | Medium | All-zero alpha -> opaque; test fixtures |
| Text/Unicode in bitmap skins | Medium | Bitmap chrome + TTF fallback; explicit `?` last resort |
| One-window limitation | Medium | Decide early; internal windows + snapping; document; transparent-canvas experiment only after v1 |
| Scope creep (EQ/visualizer/gapless/account) | High | v1 checklist; Phase 6 modular chunks (6A–6C partial shipped after v1 core); account still deferred |
| Cgo / X11 & GL build deps | Medium | Linux only (Windows/macOS out of scope); document X11/GL dev deps |
| Legal/ToS | Medium | No bundled skins/content; personal-use docs; don't log/redistribute streams |
| External tools in sandboxes | Medium | Startup checks; configurable paths; Flatpak notes |

## 13. Testing and instrumentation

### Testing pyramid

1. **Pure unit tests:** skin parser, sprite table, text lookup, queue logic,
   state transitions, config serialization, M3U, EQ biquads, FFT spectrum. Fast,
   run in CI.
2. **Fake-process integration:** replace yt-dlp/ffmpeg with Go fakes or tiny
   scripts emitting known JSON/PCM. Tests args, errors, and teardown without
   network.
3. **Opt-in live tests:** real yt-dlp + ffmpeg behind `YTM_LIVE=1` /
   `YTM_WMP_LIVE_TEST=1` (implemented; skipped in offline CI).
4. **Visual tests:** render a skin to a screenshot with Xvfb where possible;
   otherwise a manual corpus checklist. Not yet implemented.
5. **Audio tests:** fake source with silence/sine; assert frame counts, EQ gain
   response, FFT peaks, and state transitions. Current tests use fake sources
   and real short-lived fake processes.

### Commands

```sh
go test ./...
go test -race ./...
go vet ./...
go run ./tools/designlint
gofmt -l .
go build ./...

go test -fuzz=FuzzSkinOpen ./internal/skin -fuzztime=30s
YTM_LIVE=1 go test ./internal/catalog/ytdlp -run Live
YTM_LIVE=1 go test ./internal/catalog/ytmusic -run Live
```

### Instrumentation

- `log/slog` with `-debug`. Implemented.
- Current debug logs: playback start/finish, sink cancellation/source done with
  frame counts, skin warnings, dependency versions, skin sheets.
- Ring buffer of ffmpeg stderr per stream. Implemented.
- Debug overlay (`F1`): FPS/TPS, playback state, `eq`/`pl` toggles, queue index,
  position/duration, volume, shuffle/repeat/autoplay, track ID, skin name,
  missing-sprite count, cursor, sprite rects, and hit areas. Implemented.
- Log spans for resolve/open/first PCM/seek/teardown. Start/finish,
  `first_pcm_ms`, and teardown frame counts exist today.
- Never log signed URLs, cookies, or auth headers. Implemented for stream URLs
  in stderr and for playback targets.

### Performance budgets

Benchmarked in `internal/audio` and `internal/ui` (`go test -bench=. -benchmem -count=3`):

- `Update()`: ~17.2–19.7 µs/op with `0` allocs/op (`BenchmarkGameUpdate`).
- `Draw()` (unchanged frame skip via `panelcache` `drawStamp`): ~19.3–20.2 ns/op with `0` allocs/op (`BenchmarkGameDrawSkipped`); active frame with Main + EQ + 20-track Playlist + Visualizer: ~64.9–84.1 µs/op, 253 allocs (`BenchmarkGameDrawActive`, well under the 5 ms budget).
- `ComputeSpectrum` (1024-pt FFT): ~16.0–16.7 µs/op (`0` allocs/op); `EQReader` processing (1024 frames): ~15.7–16.2 µs/op (`0` allocs/op); `VisRing.Push`: ~39.2–40.5 ns/op (`0` allocs/op).
- Input latency under one frame; time-to-first-audio under ~2-3 s on a warm cache.
- Memory under a few hundred MB in a normal session.
