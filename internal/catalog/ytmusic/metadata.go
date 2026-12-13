package ytmusic

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rroy-ar/ytm-wmp/internal/catalog"
)

func parsePlaylistTarget(idOrURL string) (browseID, playlistID string) {
	if u, err := url.Parse(idOrURL); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		if list := strings.TrimSpace(u.Query().Get("list")); list != "" {
			return toBrowseID(list), strings.TrimPrefix(list, "VL")
		}
		trimmedPath := strings.TrimRight(u.Path, "/")
		if strings.HasPrefix(trimmedPath, "/browse/") {
			seg := strings.TrimSpace(strings.TrimPrefix(trimmedPath, "/browse/"))
			if seg != "" {
				return seg, strings.TrimPrefix(seg, "VL")
			}
		}
		return "", ""
	}
	return toBrowseID(idOrURL), strings.TrimPrefix(idOrURL, "VL")
}

func toBrowseID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	if strings.HasPrefix(id, "VL") || strings.HasPrefix(id, "MPREb_") {
		return id
	}
	return "VL" + id
}

type parsedMeta struct {
	artist   string
	album    string
	duration time.Duration
}

type runSegment struct {
	text       string
	hasArtist  bool
	hasAlbum   bool
	isFallback bool
}

func parseRunsMetadata(runs []textRun, allowFallback bool) parsedMeta {
	segments := splitRunSegments(runs)
	var meta parsedMeta
	var fallbackCandidates []string

	for _, seg := range segments {
		if seg.text == "" {
			continue
		}
		if d, ok := parseDurationText(seg.text); ok {
			if meta.duration == 0 {
				meta.duration = d
			}
			continue
		}
		if seg.hasArtist {
			if meta.artist == "" {
				meta.artist = seg.text
			}
			continue
		}
		if seg.hasAlbum {
			if meta.album == "" {
				meta.album = seg.text
			}
			continue
		}
		if allowFallback && seg.isFallback && !isTypeLabel(seg.text) && !isMetricSegment(seg.text) {
			fallbackCandidates = append(fallbackCandidates, seg.text)
		}
	}

	if allowFallback {
		for _, cand := range fallbackCandidates {
			if meta.artist == "" {
				meta.artist = cand
				continue
			}
			if meta.album == "" && !isYearSegment(cand) {
				meta.album = cand
			}
		}
	}
	return meta
}

func splitRunSegments(runs []textRun) []runSegment {
	var segments []runSegment
	var cur strings.Builder
	var hasArtist, hasAlbum, hasBrowse bool

	flush := func() {
		text := strings.TrimSpace(cur.String())
		if text != "" {
			segments = append(segments, runSegment{
				text:       text,
				hasArtist:  hasArtist,
				hasAlbum:   hasAlbum,
				isFallback: !hasBrowse,
			})
		}
		cur.Reset()
		hasArtist, hasAlbum, hasBrowse = false, false, false
	}

	for _, r := range runs {
		pageType, browseID := runBrowseTarget(r)
		if pageType != "" || browseID != "" {
			hasBrowse = true
		}
		switch {
		case pageType == "MUSIC_PAGE_TYPE_ARTIST" || pageType == "MUSIC_PAGE_TYPE_USER_CHANNEL" || strings.HasPrefix(browseID, "UC"):
			hasArtist = true
		case pageType == "MUSIC_PAGE_TYPE_ALBUM" || strings.HasPrefix(browseID, "MPREb_"):
			hasAlbum = true
		}

		parts := splitSeparators(r.Text)
		for i, part := range parts {
			if i > 0 {
				flush()
			}
			cur.WriteString(part)
		}
	}
	flush()
	return segments
}

func splitSeparators(s string) []string {
	// Split on InnerTube's middle-dot / bullet separators (" • " or " · ").
	if !strings.ContainsAny(s, "•·") {
		return []string{s}
	}
	var out []string
	start := 0
	for i, r := range s {
		if r == '•' || r == '·' {
			out = append(out, s[start:i])
			start = i + len(string(r))
		}
	}
	out = append(out, s[start:])
	return out
}

func runBrowseTarget(r textRun) (pageType, browseID string) {
	if r.NavigationEndpoint == nil || r.NavigationEndpoint.BrowseEndpoint == nil {
		return "", ""
	}
	be := r.NavigationEndpoint.BrowseEndpoint
	browseID = be.BrowseID
	if be.BrowseEndpointContextSupportedConfigs != nil &&
		be.BrowseEndpointContextSupportedConfigs.BrowseEndpointContextMusicConfig != nil {
		pageType = be.BrowseEndpointContextSupportedConfigs.BrowseEndpointContextMusicConfig.PageType
	}
	return pageType, browseID
}

func isTypeLabel(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "song", "video", "single", "ep", "album", "playlist", "episode", "podcast", "live":
		return true
	default:
		return false
	}
}

func isMetricSegment(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	for _, suffix := range []string{" plays", " play", " views", " view", " likes", " like", " subscribers"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func isYearSegment(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s[0] == '1' || s[0] == '2'
}

func parseDurationText(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	parts := strings.Split(s, ":")
	if len(parts) != 2 && len(parts) != 3 {
		return 0, false
	}
	vals := make([]int, len(parts))
	for i, p := range parts {
		if p == "" {
			return 0, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0, false
		}
		if i > 0 && n >= 60 {
			return 0, false
		}
		vals[i] = n
	}

	var totalSec int
	if len(vals) == 2 {
		totalSec = vals[0]*60 + vals[1]
	} else {
		totalSec = vals[0]*3600 + vals[1]*60 + vals[2]
	}
	return time.Duration(totalSec) * time.Second, true
}

func joinRunsText(tr *textRuns) string {
	if tr == nil || len(tr.Runs) == 0 {
		return ""
	}
	var b strings.Builder
	for _, r := range tr.Runs {
		b.WriteString(r.Text)
	}
	return strings.TrimSpace(b.String())
}

func toCatalogThumbnails(thumbs []thumbnailItem) []catalog.Thumbnail {
	if len(thumbs) == 0 {
		return nil
	}
	out := make([]catalog.Thumbnail, len(thumbs))
	for i, t := range thumbs {
		out[i] = catalog.Thumbnail{URL: t.URL, Width: t.Width, Height: t.Height}
	}
	return out
}

func pickThumbnail(thumbs, fallbackThumbs []thumbnailItem, id string) string {
	if u := pickBestThumbnailURL(thumbs); u != "" {
		return u
	}
	return catalog.PickThumbnail(toCatalogThumbnails(fallbackThumbs), "", id)
}

func pickBestThumbnailURL(thumbs []thumbnailItem) string {
	return catalog.PickThumbnail(toCatalogThumbnails(thumbs), "", "")
}
