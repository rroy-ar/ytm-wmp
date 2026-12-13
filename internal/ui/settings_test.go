package ui

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/playback"
	"github.com/rroy-ar/ytm-wmp/internal/store"
)

func TestSettingsTransitionButtons(t *testing.T) {
	if playback.MaxCrossfade != store.MaxCrossfadeSec*time.Second {
		t.Fatalf("store caps the crossfade at %ds, playback at %v", store.MaxCrossfadeSec, playback.MaxCrossfade)
	}
	const sec = time.Second
	for name, tc := range map[string]struct {
		from   playback.Transitions
		widget string
		want   playback.Transitions // equal to from: no command expected
	}{
		"gapless off keeps seconds": {playback.Transitions{Gapless: true, Crossfade: 5 * sec}, WidgetSettingsGapless, playback.Transitions{Crossfade: 5 * sec}},
		"gapless on":                {playback.Transitions{}, WidgetSettingsGapless, playback.Transitions{Gapless: true}},
		"longer":                    {playback.Transitions{Gapless: true, Crossfade: 5 * sec}, WidgetSettingsFadeUp, playback.Transitions{Gapless: true, Crossfade: 6 * sec}},
		"longer enables gapless":    {playback.Transitions{}, WidgetSettingsFadeUp, playback.Transitions{Gapless: true, Crossfade: sec}},
		"shorter":                   {playback.Transitions{Gapless: true, Crossfade: sec}, WidgetSettingsFadeDown, playback.Transitions{Gapless: true}},
		"already off":               {playback.Transitions{Gapless: true}, WidgetSettingsFadeDown, playback.Transitions{Gapless: true}},
		"already longest":           {playback.Transitions{Gapless: true, Crossfade: playback.MaxCrossfade}, WidgetSettingsFadeUp, playback.Transitions{Gapless: true, Crossfade: playback.MaxCrossfade}},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := newFakeController()
			g := NewGame(context.Background(), nil, ctrl, &fakeAudioLifecycle{})
			defer g.Close()
			g.openSettings()
			g.snap = playback.Snapshot{Transitions: tc.from}
			g.onClick(tc.widget)

			ctrl.mu.Lock()
			defer ctrl.mu.Unlock()
			if tc.want == tc.from {
				if len(ctrl.cmds) != 0 {
					t.Fatalf("cmds = %+v, want none", ctrl.cmds)
				}
				return
			}
			if len(ctrl.cmds) != 1 || ctrl.cmds[0] != (playback.SetTransitions{Transitions: tc.want}) {
				t.Fatalf("cmds = %+v, want SetTransitions %+v", ctrl.cmds, tc.want)
			}
		})
	}
}

func TestTransitionsArePersisted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	ctrl := newFakeController()
	ctrl.setSnapshot(playback.Snapshot{Index: -1, Transitions: playback.Transitions{Gapless: true, Crossfade: 5 * time.Second}})
	g := NewGame(context.Background(), nil, ctrl, &fakeAudioLifecycle{}, WithConfigPath(path))
	g.markConfigDirty()
	g.Close()

	cfg, _, err := store.Load(path)
	if err != nil || !cfg.Gapless || cfg.CrossfadeSec != 5 {
		t.Fatalf("saved gapless %v, crossfade %d (err %v), want true, 5", cfg.Gapless, cfg.CrossfadeSec, err)
	}
}
