package catalog

import (
	"testing"

	"github.com/rroy-ar/ytm-wmp/internal/model"
)

func TestPickThumbnail(t *testing.T) {
	thumbs := []Thumbnail{
		{URL: "https://i.ytimg.com/vi_webp/abc/360.webp", Width: 360, Height: 360},
		{URL: "https://i.ytimg.com/vi/abc/hqdefault.jpg", Width: 360, Height: 360},
		{URL: "https://i.ytimg.com/vi/abc/maxres.jpg", Width: 1280, Height: 720},
	}
	if got := PickThumbnail(thumbs, "", "dQw4w9WgXcQ"); got != "https://i.ytimg.com/vi/abc/hqdefault.jpg" {
		t.Fatalf("PickThumbnail tie-break = %q, want non-WebP jpg", got)
	}

	// Closest to 360px wins.
	sized := []Thumbnail{
		{URL: "https://cdn.example/small.jpg", Width: 120, Height: 90},
		{URL: "https://cdn.example/mid.jpg", Width: 480, Height: 360},
	}
	if got := PickThumbnail(sized, "", ""); got != "https://cdn.example/mid.jpg" {
		t.Fatalf("PickThumbnail closest = %q, want mid.jpg", got)
	}

	// Falls back to DefaultThumbnailURL ONLY for valid 11-char video IDs.
	if got := PickThumbnail(nil, "", "dQw4w9WgXcQ"); got != model.DefaultThumbnailURL("dQw4w9WgXcQ") {
		t.Fatalf("PickThumbnail videoID fallback = %q", got)
	}
	// Never synthesizes /vi/<playlistID>/hqdefault.jpg 404 URLs for collections.
	for _, colID := range []string{"PL1234567890abcdef", "MPREb_K8qWMWVqXGi", "UC_channel_id_123"} {
		if got := PickThumbnail(nil, "", colID); got != "" {
			t.Fatalf("PickThumbnail(nil, '', %q) = %q, want empty string", colID, got)
		}
	}

	// Non-HTTP fallback URLs are ignored.
	if got := PickThumbnail(nil, "javascript:alert(1)", "PL1234567890"); got != "" {
		t.Fatalf("PickThumbnail unsafe fallback = %q, want empty", got)
	}
}

func TestClampLimit(t *testing.T) {
	if got := ClampLimit(0, 10, 50); got != 10 {
		t.Fatalf("ClampLimit(0) = %d, want 10", got)
	}
	if got := ClampLimit(-5, 10, 50); got != 10 {
		t.Fatalf("ClampLimit(-5) = %d, want 10", got)
	}
	if got := ClampLimit(120, 10, 50); got != 50 {
		t.Fatalf("ClampLimit(120) = %d, want 50", got)
	}
	if got := ClampLimit(25, 10, 50); got != 25 {
		t.Fatalf("ClampLimit(25) = %d, want 25", got)
	}
}

func TestYouTubeHostPlaylistAndDirectTrackGuards(t *testing.T) {
	if !IsYouTubeHost("https://music.youtube.com/watch?v=dQw4w9WgXcQ") {
		t.Fatal("expected music.youtube.com to pass IsYouTubeHost")
	}
	if !IsYouTubeHost("https://youtu.be/dQw4w9WgXcQ") {
		t.Fatal("expected youtu.be to pass IsYouTubeHost")
	}
	if IsYouTubeHost("https://example.com/playlist?list=PL1234567890abcdef") {
		t.Fatal("expected example.com to fail IsYouTubeHost")
	}
	if IsPlaylistTarget("https://example.com/playlist?list=PL1234567890abcdef") {
		t.Fatal("non-YouTube playlist URL must be rejected by IsPlaylistTarget")
	}
	if IsPlaylistTarget("https://evil.com/browse/MPREb_K8qWMWVqXGi") {
		t.Fatal("non-YouTube browse URL must be rejected by IsPlaylistTarget")
	}
	if !IsDirectTrackTarget("dQw4w9WgXcQ") || !IsDirectTrackTarget("https://music.youtube.com/watch?v=dQw4w9WgXcQ") {
		t.Fatal("expected valid video ID / YouTube URL to satisfy IsDirectTrackTarget")
	}
	if IsDirectTrackTarget("https://example.com/watch?v=dQw4w9WgXcQ") {
		t.Fatal("expected non-YouTube URL to fail IsDirectTrackTarget")
	}
}
