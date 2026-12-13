package ui

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/store"
)

func TestSettingsCrossfadeButtons(t *testing.T) {
	if playback.MaxCrossfade != store.MaxCrossfadeSec*time.Second {
		t.Fatalf("store caps the crossfade at %ds, playback at %v", store.MaxCrossfadeSec, playback.MaxCrossfade)
	}
	for name, tc := range map[string]struct {
		from   time.Duration
		widget string
		want   time.Duration // equal to from: no command expected
	}{
		"turn on":         {0, WidgetSettingsFadeUp, time.Second},
		"longer":          {5 * time.Second, WidgetSettingsFadeUp, 6 * time.Second},
		"turn off":        {time.Second, WidgetSettingsFadeDown, 0},
		"already off":     {0, WidgetSettingsFadeDown, 0},
		"already longest": {playback.MaxCrossfade, WidgetSettingsFadeUp, playback.MaxCrossfade},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := newFakeController()
			g := NewGame(context.Background(), nil, ctrl, &fakeAudioLifecycle{})
			defer g.Close()
			g.openSettings()
			g.snap = playback.Snapshot{Crossfade: tc.from}
			g.onClick(tc.widget)

			ctrl.mu.Lock()
			defer ctrl.mu.Unlock()
			if tc.want == tc.from {
				if len(ctrl.cmds) != 0 {
					t.Fatalf("cmds = %+v, want none", ctrl.cmds)
				}
				return
			}
			if len(ctrl.cmds) != 1 || ctrl.cmds[0] != (playback.SetCrossfade{Duration: tc.want}) {
				t.Fatalf("cmds = %+v, want SetCrossfade %v", ctrl.cmds, tc.want)
			}
		})
	}
}

func TestCrossfadeIsPersisted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	ctrl := newFakeController()
	ctrl.setSnapshot(playback.Snapshot{Index: -1, Crossfade: 5 * time.Second})
	g := NewGame(context.Background(), nil, ctrl, &fakeAudioLifecycle{}, WithConfigPath(path))
	g.markConfigDirty()
	g.Close()

	cfg, _, err := store.Load(path)
	if err != nil || cfg.CrossfadeSec != 5 {
		t.Fatalf("saved crossfade %d (err %v), want 5", cfg.CrossfadeSec, err)
	}
}
