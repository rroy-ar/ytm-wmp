package main

import "go/token"

// rule is one documented design decision and the check that enforces it.
type rule struct {
	name    string
	summary string
	doc     string // where the decision is written down
	check   func(prog *program, report reporter)
}

type reporter func(pos token.Pos, format string, args ...any)

const planDoc = "docs/plan/winamp-ytm-player.md"

var allRules = []*rule{
	{
		name:    "layering",
		summary: "packages only import the module packages their layer allows",
		doc:     "AGENTS.md Architectural Boundaries; " + planDoc + " section 4",
		check:   checkLayering,
	},
	{
		name:    "dependencies",
		summary: "third-party modules are approved and stay in the packages that wrap them",
		doc:     planDoc + " section 3, Deliberately not doing; docs/adr/0001-audio-backend.md",
		check:   checkDependencies,
	},
	{
		name:    "draw-pure",
		summary: "nothing reachable from Draw() does I/O, runs a process, decodes, or creates textures",
		doc:     "AGENTS.md Keep Draw() pure; " + planDoc + " section 4, Runtime flow",
		check:   checkDrawPure,
	},
	{
		name:    "texture-thread",
		summary: "UI goroutines never create textures; uploads happen in Update()",
		doc:     "AGENTS.md Keep Draw() pure; docs/adr/0003-playback-actor-and-catalog-split.md",
		check:   checkTextureThread,
	},
	{
		name:    "actor-state",
		summary: "playback workers never write actor or queue state; they send a workerMsg",
		doc:     "AGENTS.md Single playback state owner; docs/adr/0003-playback-actor-and-catalog-split.md",
		check:   checkActorState,
	},
	{
		name:    "snapshot-readonly",
		summary: "Snapshot.Queue is shared and never modified in place",
		doc:     "docs/adr/0003-playback-actor-and-catalog-split.md; " + planDoc + " section 5",
		check:   checkSnapshotReadonly,
	},
	{
		name:    "ui-audio",
		summary: "the UI controls playback with Commands, never through the audio sink",
		doc:     planDoc + " section 4, Rules; docs/adr/0003-playback-actor-and-catalog-split.md",
		check:   checkUIAudio,
	},
	{
		name:    "audio-teardown",
		summary: "the source is closed before PauseAndStopReading, or a stalled read blocks it",
		doc:     "docs/adr/0001-audio-backend.md; " + planDoc + " section 7.3",
		check:   checkAudioTeardown,
	},
	{
		name:    "rejected-api",
		summary: "APIs and options that a decision record rejected stay unused",
		doc:     "docs/adr/ 0001, 0004, 0005, 0006; " + planDoc + " section 7.1",
		check:   checkRejectedAPI,
	},
	{
		name:    "subprocess",
		summary: "processes start only in their wrappers, and never through a shell",
		doc:     planDoc + " sections 3 and 7.2",
		check:   checkSubprocess,
	},
	{
		name:    "bounded-read",
		summary: "io.ReadAll reads from an io.LimitReader",
		doc:     planDoc + " sections 6.1, 6.4 and 9",
		check:   checkBoundedRead,
	},
	{
		name:    "atomic-write",
		summary: "files are written with store.AtomicWriteFile",
		doc:     planDoc + " section 3 (D7) and section 10",
		check:   checkAtomicWrite,
	},
	{
		name:    "no-secret-logs",
		summary: "signed stream URLs, cookies and auth headers are not logged or put in errors",
		doc:     "AGENTS.md Clean subprocess teardown; " + planDoc + " section 13, Instrumentation",
		check:   checkNoSecretLogs,
	},
	{
		name:    "no-account",
		summary: "only unauthenticated endpoints: no cookies or auth headers",
		doc:     planDoc + " section 3, Deliberately not doing, and section 9.2",
		check:   checkNoAccount,
	},
	{
		name:    "live-test-gate",
		summary: "TestLive* tests skip unless YTM_LIVE or YTM_WMP_LIVE_TEST is set",
		doc:     "AGENTS.md Test with fakes, gate live tests",
		check:   checkLiveTestGate,
	},
}

// layer says what a package may import from this module. never also covers
// indirect imports. A nil only means "anything not in never".
type layer struct {
	only  []string
	never []string
}

var (
	none   = []string{}
	noGUI  = []string{"internal/ui", "internal/playback", "internal/ytdlp", ebitenPath}
	layers = map[string]layer{
		"internal/model":           {only: none},
		"internal/ttlcache":        {only: none},
		"internal/executil":        {only: none},
		"internal/ytdlp":           {only: []string{"internal/model", "internal/ttlcache", "internal/executil"}},
		"internal/store":           {only: []string{"internal/model"}, never: noGUI},
		"internal/m3u":             {only: []string{"internal/model"}, never: noGUI},
		"internal/artwork":         {only: []string{"internal/store"}, never: noGUI},
		"internal/skin":            {only: none, never: noGUI},
		"internal/catalog":         {only: []string{"internal/model"}, never: noGUI},
		"internal/catalog/ytdlp":   {never: noGUI},
		"internal/catalog/ytmusic": {never: noGUI},
		"internal/playback": {
			only:  []string{"internal/audio", "internal/model"},
			never: []string{"internal/ui", "internal/catalog", "internal/ytdlp"},
		},
		"internal/ui":          {never: []string{"internal/ytdlp"}},
		"internal/ui/skinview": {only: []string{"internal/skin"}},
	}
)

const (
	ebitenPath      = "github.com/hajimehoshi/ebiten/v2"
	ebitenAudioPath = ebitenPath + "/audio"
)

// thirdParty maps an import path prefix to the packages that may use it. The
// longest matching prefix wins; an import without one is not approved.
var thirdParty = map[string][]string{
	ebitenPath:                  {"cmd/ytm-wmp", "internal/ui", "internal/ui/skinview"},
	ebitenAudioPath:             {"internal/audio"},
	"github.com/godbus/dbus/v5": {"internal/mpris"},
	"github.com/jezek/xgb":      {"internal/winshape"},
	"golang.org/x/image":        {"internal/artwork", "internal/skin", "internal/ui"},
}

// rejectedAPI maps a types.Func full name to why it was rejected.
var rejectedAPI = map[string]string{
	ebitenPath + ".SetWindowMousePassthrough":               "toggling mouse passthrough races with fast clicks; internal/winshape shapes the window instead (ADR 0005)",
	ebitenPath + ".SetCursorShape":                          "replaces the skin's cursor; internal/winshape sets the window's cursor (ADR 0006)",
	ebitenPath + ".SetCursorMode":                           "replaces the skin's cursor; internal/winshape sets the window's cursor (ADR 0006)",
	"(*" + ebitenAudioPath + ".Player).Close":               "deprecated; tear down with PauseAndStopReading (ADR 0001)",
	"(*" + ebitenAudioPath + ".Player).SetPosition":         "panics on the ffmpeg pipe; seek by opening a new source (ADR 0001)",
	"(*" + ebitenAudioPath + ".Player).Rewind":              "panics on the ffmpeg pipe; seek by opening a new source (ADR 0001)",
	"(*" + ebitenAudioPath + ".Context).NewPlayer":          "expects 16-bit PCM; use NewPlayerF32 (ADR 0001)",
	"(*" + ebitenAudioPath + ".Context).NewPlayerFromBytes": "expects 16-bit PCM; use NewPlayerF32 (ADR 0001)",
}

// rejectedText maps text in string constants to why it was rejected.
var rejectedText = map[string]string{
	"nobuffer":           "+nobuffer makes ffmpeg drop the first 20 ms of a track (ADR 0004)",
	"_NET_WM_MOVERESIZE": "the window manager swallows the button release the UI waits for (ADR 0005)",
}

// subprocessFiles are the only files that may start a process.
var subprocessFiles = []string{
	"internal/audio/ffmpeg.go",
	"internal/deps/deps.go",
	"internal/executil/executil.go",
	"internal/ui/clipboard.go",
	"internal/ui/skinpicker.go",
	"tools/designlint/load.go",
}

var shells = []string{"sh", "bash", "zsh", "dash", "/bin/sh", "/bin/bash"}

// fileWriters create or replace files without AtomicWriteFile's guarantees.
var fileWriters = []string{
	"os.WriteFile", "os.Create", "os.CreateTemp", "os.OpenFile", "os.Rename",
}

// secretNames are identifiers that hold a signed URL or a credential.
var secretNames = []string{"streamurl", "signedurl", "cookie", "cookies", "authheader", "authorization"}

// redactors return text that is safe to log.
var redactors = []string{"RedactURLQueries", "redactStreamURL", "FormatCommandError"}

var liveTestGates = []string{"YTM_LIVE", "YTM_WMP_LIVE_TEST"}
