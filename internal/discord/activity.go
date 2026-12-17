package discord

import (
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/rroy-ar/ytm-wmp/internal/model"
	"github.com/rroy-ar/ytm-wmp/internal/playback"
)

const (
	activityListening = 2

	// Discord rejects an activity whose texts or URLs are outside these limits.
	minText     = 2
	maxText     = 128
	maxImageURL = 256

	// startTolerance absorbs jitter in the reported position, so that only a
	// seek, a restart or a real stall moves Discord's progress bar.
	startTolerance = 2 * time.Second
)

type activity struct {
	Type       int        `json:"type"`
	Details    string     `json:"details,omitempty"`
	State      string     `json:"state,omitempty"`
	Timestamps timestamps `json:"timestamps"`
	Assets     *assets    `json:"assets,omitempty"`
	Buttons    []button   `json:"buttons,omitempty"`
}

// timestamps are Unix milliseconds. Discord draws a progress bar from them.
type timestamps struct {
	Start int64 `json:"start"`
	End   int64 `json:"end,omitempty"`
}

type assets struct {
	LargeImage string `json:"large_image"`
	LargeText  string `json:"large_text,omitempty"`
}

type button struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// activityFor describes snap for Discord. A nil activity means there is
// nothing to show. settled is false while a track is loading or seeking, when
// whatever is already shown should stay.
func activityFor(snap playback.Snapshot, now time.Time) (act *activity, settled bool) {
	switch snap.State {
	case playback.StateResolving, playback.StateSeeking:
		return nil, false
	case playback.StatePlaying:
	default:
		return nil, true
	}

	title := strings.TrimSpace(snap.Track.Title)
	if title == "" {
		title = strings.TrimSpace(snap.Track.ID)
	}
	start := now.Add(-snap.Position)
	act = &activity{
		Type:       activityListening,
		Details:    fitText(title),
		State:      fitText(snap.Track.Artist),
		Timestamps: timestamps{Start: start.UnixMilli()},
	}

	duration := snap.Duration
	if duration <= 0 {
		duration = snap.Track.Duration
	}
	if duration > 0 {
		act.Timestamps.End = start.Add(duration).UnixMilli()
	}
	if image := imageURL(snap.Track); image != "" {
		act.Assets = &assets{LargeImage: image, LargeText: fitText(snap.Track.Album)}
	}
	if id := model.VideoID(snap.Track.ID); id != "" {
		act.Buttons = []button{{
			Label: "Open in YouTube Music",
			URL:   "https://music.youtube.com/watch?v=" + id,
		}}
	}
	return act, true
}

// sameActivity reports whether Discord would show a and b alike.
func sameActivity(a, b *activity) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Details == b.Details &&
		a.State == b.State &&
		closeTo(a.Timestamps.Start, b.Timestamps.Start) &&
		closeTo(a.Timestamps.End, b.Timestamps.End) &&
		sameAssets(a.Assets, b.Assets) &&
		slices.Equal(a.Buttons, b.Buttons)
}

func closeTo(a, b int64) bool {
	return max(a-b, b-a) <= startTolerance.Milliseconds()
}

func sameAssets(a, b *assets) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func imageURL(track model.Track) string {
	u := strings.TrimSpace(track.ThumbnailURL)
	if u != "" && len(u) <= maxImageURL {
		return u
	}
	return model.DefaultThumbnailURL(track.ID)
}

// fitText makes s fit Discord's limits, which count UTF-16 code units.
func fitText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	units := 0
	cut := 0 // end of the longest prefix that leaves room for an ellipsis
	for i, r := range s {
		if units <= maxText-1 {
			cut = i
		}
		units += max(utf16.RuneLen(r), 1)
	}
	if units > maxText {
		return s[:cut] + "…"
	}
	if units < minText {
		// A zero-width space counts towards the length without showing.
		return s + "\u200b"
	}
	return s
}
