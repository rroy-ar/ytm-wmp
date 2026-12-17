package discord

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf16"

	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
)

type fakeController struct {
	mu   sync.Mutex
	snap playback.Snapshot
	at   time.Time // when snap was set; a playing position advances from here
	ch   chan struct{}
}

func newFakeController() *fakeController {
	return &fakeController{ch: make(chan struct{}, 1)}
}

func (c *fakeController) Snapshot() playback.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	snap := c.snap
	if snap.State == playback.StatePlaying {
		snap.Position += time.Since(c.at)
	}
	return snap
}

func (c *fakeController) Subscribe() (<-chan struct{}, func()) {
	return c.ch, func() {}
}

func (c *fakeController) set(snap playback.Snapshot) {
	c.mu.Lock()
	c.snap, c.at = snap, time.Now()
	c.mu.Unlock()
	select {
	case c.ch <- struct{}{}:
	default:
	}
}

// fakeDiscord accepts connections and records the activities it receives.
type fakeDiscord struct {
	t       *testing.T
	offline bool
	reject  bool

	mu    sync.Mutex
	dials int
	conn  net.Conn
	got   []*activity
	pongs int
}

func (d *fakeDiscord) dial(context.Context) (net.Conn, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dials++
	if d.offline {
		return nil, errors.New("offline")
	}
	client, server := net.Pipe()
	d.conn = server
	go d.serve(server)
	return client, nil
}

func (d *fakeDiscord) serve(conn net.Conn) {
	for {
		f, err := readFrame(conn)
		if err != nil {
			return
		}
		switch f.op {
		case opHandshake:
			var hello struct {
				V        int    `json:"v"`
				ClientID string `json:"client_id"`
			}
			if err := json.Unmarshal(f.payload, &hello); err != nil || hello.V != 1 || hello.ClientID != appID {
				d.t.Errorf("handshake = %s (err %v)", f.payload, err)
			}
			if d.reject {
				_ = writeFrame(conn, opClose, []byte(`{"code":4000,"message":"Invalid Client ID"}`))
				continue
			}
			_ = writeFrame(conn, opFrame, []byte(`{"cmd":"DISPATCH","evt":"READY"}`))
		case opFrame:
			var req struct {
				Cmd  string `json:"cmd"`
				Args struct {
					PID      int       `json:"pid"`
					Activity *activity `json:"activity"`
				} `json:"args"`
			}
			if err := json.Unmarshal(f.payload, &req); err != nil || req.Cmd != "SET_ACTIVITY" || req.Args.PID == 0 {
				d.t.Errorf("request = %s (err %v)", f.payload, err)
			}
			d.mu.Lock()
			d.got = append(d.got, req.Args.Activity)
			d.mu.Unlock()
			_ = writeFrame(conn, opFrame, []byte(`{"cmd":"SET_ACTIVITY","evt":null}`))
		case opPong:
			d.mu.Lock()
			d.pongs++
			d.mu.Unlock()
		}
	}
}

// titles returns what has been shown so far, with "" for a cleared presence.
func (d *fakeDiscord) titles() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, a := range d.got {
		if a == nil {
			out = append(out, "")
		} else {
			out = append(out, a.Details)
		}
	}
	return strings.Join(out, "|")
}

func playing(title string) playback.Snapshot {
	return playback.Snapshot{
		State:    playback.StatePlaying,
		Track:    model.Track{ID: "0wRYvsfhsR8", Title: title, Artist: "Artist"},
		Duration: 3 * time.Minute,
	}
}

func inState(snap playback.Snapshot, state playback.State) playback.Snapshot {
	snap.State = state
	return snap
}

func wantTitles(t *testing.T, d *fakeDiscord, want string) {
	t.Helper()
	synctest.Wait()
	if got := d.titles(); got != want {
		t.Fatalf("shown = %q, want %q", got, want)
	}
}

func runPresence(t *testing.T, d *fakeDiscord, test func(t *testing.T, c *fakeController)) {
	t.Helper()
	runSwitchable(t, d, true, func(t *testing.T, c *fakeController, _ *Presence) { test(t, c) })
}

func runSwitchable(t *testing.T, d *fakeDiscord, enabled bool, test func(*testing.T, *fakeController, *Presence)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		d.t = t
		c := newFakeController()
		p := start(c, enabled, d.dial)
		defer func() {
			p.Close()
			synctest.Wait()
		}()
		test(t, c, p)
	})
}

func TestPresenceFollowsPlayback(t *testing.T) {
	d := &fakeDiscord{}
	runPresence(t, d, func(t *testing.T, c *fakeController) {
		time.Sleep(time.Minute)
		synctest.Wait()
		if d.dials != 0 {
			t.Fatalf("dialled %d times with nothing playing", d.dials)
		}

		c.set(playing("One"))
		wantTitles(t, d, "One")

		// Unrelated changes, such as the volume, send nothing.
		time.Sleep(time.Minute)
		c.ch <- struct{}{}
		time.Sleep(time.Minute)
		wantTitles(t, d, "One")

		// The old track stays while the next one loads.
		c.set(inState(playing("Two"), playback.StateResolving))
		wantTitles(t, d, "One")
		c.set(playing("Two"))
		wantTitles(t, d, "One|Two")

		time.Sleep(time.Minute)
		c.set(inState(playing("Two"), playback.StatePaused))
		wantTitles(t, d, "One|Two|")
	})
}

func TestPresenceSeekMovesProgress(t *testing.T) {
	d := &fakeDiscord{}
	runPresence(t, d, func(t *testing.T, c *fakeController) {
		c.set(playing("One"))
		time.Sleep(10 * time.Second)
		sought := playing("One")
		sought.Position = time.Minute
		c.set(sought)
		wantTitles(t, d, "One|One")
		ts := d.got[1].Timestamps
		if want := time.Now().Add(-time.Minute).UnixMilli(); ts.Start != want {
			t.Errorf("start = %d, want %d", ts.Start, want)
		}
		if got := ts.End - ts.Start; got != (3 * time.Minute).Milliseconds() {
			t.Errorf("end - start = %d ms, want 3 minutes", got)
		}
	})
}

func TestPresenceRateLimitKeepsLatest(t *testing.T) {
	d := &fakeDiscord{}
	runPresence(t, d, func(t *testing.T, c *fakeController) {
		for _, title := range []string{"One", "Two", "Three", "Four"} {
			c.set(playing(title))
			synctest.Wait()
		}
		wantTitles(t, d, "One")
		time.Sleep(sendInterval)
		wantTitles(t, d, "One|Four")
	})
}

func TestPresenceReconnects(t *testing.T) {
	d := &fakeDiscord{offline: true}
	runPresence(t, d, func(t *testing.T, c *fakeController) {
		for range 60 { // playback changes must not cause extra attempts
			c.set(playing("One"))
			time.Sleep(time.Second)
		}
		synctest.Wait()
		d.mu.Lock()
		if d.dials < 3 || d.dials > 5 {
			t.Errorf("dialled %d times in a minute, want about 4", d.dials)
		}
		d.offline = false
		d.mu.Unlock()
		time.Sleep(dialInterval)
		wantTitles(t, d, "One")

		_ = d.conn.Close() // Discord restarts
		time.Sleep(dialInterval)
		wantTitles(t, d, "One|One")
	})
}

func TestPresenceSwitch(t *testing.T) {
	d := &fakeDiscord{}
	runSwitchable(t, d, false, func(t *testing.T, c *fakeController, p *Presence) {
		c.set(playing("One"))
		time.Sleep(time.Minute)
		synctest.Wait()
		if d.dials != 0 {
			t.Fatalf("dialled %d times while disabled", d.dials)
		}

		p.SetEnabled(true)
		wantTitles(t, d, "One")

		p.SetEnabled(false)
		synctest.Wait()
		if err := writeFrame(d.conn, opPing, nil); err == nil {
			t.Fatal("still connected after being disabled")
		}

		// Turning it back on is bound by the rate limit, not the dial interval.
		p.SetEnabled(true)
		time.Sleep(sendInterval)
		wantTitles(t, d, "One|One")
	})
}

func TestPresenceAnswersPing(t *testing.T) {
	d := &fakeDiscord{}
	runPresence(t, d, func(t *testing.T, c *fakeController) {
		c.set(playing("One"))
		synctest.Wait()
		if err := writeFrame(d.conn, opPing, []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if d.pongs != 1 {
			t.Fatalf("pongs = %d, want 1", d.pongs)
		}
	})
}

func TestPresenceStopsOnInvalidAppID(t *testing.T) {
	d := &fakeDiscord{reject: true}
	runPresence(t, d, func(t *testing.T, c *fakeController) {
		c.set(playing("One"))
		time.Sleep(time.Hour)
		synctest.Wait()
		if d.dials != 1 {
			t.Fatalf("dialled %d times, want 1", d.dials)
		}
	})
}

func TestCloseInterruptsHandshake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		defer server.Close()
		c := newFakeController()
		c.set(playing("One"))
		p := start(c, true, func(context.Context) (net.Conn, error) { return client, nil })
		synctest.Wait() // blocked: nobody reads the handshake
		began := time.Now()
		p.Close()
		if waited := time.Since(began); waited != 0 {
			t.Fatalf("Close took %v", waited)
		}
	})
}

func TestActivityFor(t *testing.T) {
	now := time.UnixMilli(1_000_000_000)
	snap := playback.Snapshot{
		State:    playback.StatePlaying,
		Position: 10 * time.Second,
		Track: model.Track{
			ID: "0wRYvsfhsR8", Title: " X ", Artist: "Artist", Album: "Album",
			Duration: time.Minute, ThumbnailURL: "https://example.com/cover.jpg",
		},
	}
	act, settled := activityFor(snap, now)
	if !settled {
		t.Fatal("playing is not settled")
	}
	got, err := json.Marshal(act)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":2,"details":"X` + "\u200b" + `","state":"Artist",` +
		`"timestamps":{"start":999990000,"end":1000050000},` +
		`"assets":{"large_image":"https://example.com/cover.jpg","large_text":"Album"},` +
		`"buttons":[{"label":"Open in YouTube Music","url":"https://music.youtube.com/watch?v=0wRYvsfhsR8"}]}`
	if string(got) != want {
		t.Errorf("activity =\n%s\nwant\n%s", got, want)
	}

	snap.Track.ThumbnailURL = "https://example.com/" + strings.Repeat("x", maxImageURL)
	act, _ = activityFor(snap, now)
	if want := model.DefaultThumbnailURL(snap.Track.ID); act.Assets.LargeImage != want {
		t.Errorf("overlong image = %q, want %q", act.Assets.LargeImage, want)
	}

	for _, state := range []playback.State{playback.StateIdle, playback.StatePaused, playback.StateEnded, playback.StateError} {
		if act, settled := activityFor(inState(snap, state), now); act != nil || !settled {
			t.Errorf("%v: activity %v, settled %v; want a cleared presence", state, act, settled)
		}
	}
}

func TestFitText(t *testing.T) {
	for _, in := range []string{"a", "é", "ok", strings.Repeat("a", 128), strings.Repeat("a", 129), strings.Repeat("🎵", 100)} {
		got := fitText(in)
		if n := len(utf16.Encode([]rune(got))); n < minText || n > maxText {
			t.Errorf("fitText(%q) has %d UTF-16 units", in, n)
		}
	}
	if got := fitText("  "); got != "" {
		t.Errorf("blank text = %q", got)
	}
	if in := strings.Repeat("a", 128); fitText(in) != in {
		t.Error("text at the limit was changed")
	}
}

func TestSocketPathsCoverSandboxedClients(t *testing.T) {
	paths := socketPaths(func(key string) string {
		return map[string]string{"XDG_RUNTIME_DIR": "/run/user/1"}[key]
	})
	for _, want := range []string{
		"/run/user/1/discord-ipc-0",
		"/run/user/1/app/com.discordapp.Discord/discord-ipc-0",
		"/run/user/1/snap.discord/discord-ipc-9",
		"/tmp/discord-ipc-0",
	} {
		if !slices.Contains(paths, want) {
			t.Errorf("%s is not searched", want)
		}
	}
}

func TestDialSocket(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	ln, err := net.Listen("unix", filepath.Join(dir, "discord-ipc-1"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := dialSocket(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := conn.RemoteAddr().String(); got != ln.Addr().String() {
		t.Errorf("connected to %s, want %s", got, ln.Addr())
	}
}

func TestReadFrameRejectsOversize(t *testing.T) {
	header := string([]byte{1, 0, 0, 0, 0xff, 0xff, 0xff, 0xff})
	if _, err := readFrame(strings.NewReader(header)); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("err = %v, want a size limit error", err)
	}
}
