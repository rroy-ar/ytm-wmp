package ytmusic

import (
	"strings"

	"github.com/rroy-ar/ytm-wmp/internal/catalog"
	"github.com/rroy-ar/ytm-wmp/internal/model"
)

func extractSearchItems[T any](
	resp searchResponse,
	limit int,
	idOf func(T) string,
	fromCard func(*musicCardShelfRenderer) (T, bool),
	fromListItem func(*responsiveListItem) (T, bool),
) []T {
	sections := resp.sections()
	items := make([]T, 0, limit)
	seen := make(map[string]struct{}, limit)
	add := func(v T, ok bool) bool {
		if !ok {
			return false
		}
		id := idOf(v)
		if id == "" {
			return false
		}
		if _, dup := seen[id]; dup {
			return false
		}
		seen[id] = struct{}{}
		items = append(items, v)
		return limit > 0 && len(items) >= limit
	}

	for _, sec := range sections {
		if sec.MusicCardShelfRenderer != nil {
			if add(fromCard(sec.MusicCardShelfRenderer)) {
				return items
			}
			for _, item := range sec.MusicCardShelfRenderer.Contents {
				if item.MusicResponsiveListItemRenderer != nil {
					if add(fromListItem(item.MusicResponsiveListItemRenderer)) {
						return items
					}
				}
			}
		}
		if sec.MusicShelfRenderer != nil {
			for _, item := range sec.MusicShelfRenderer.Contents {
				if item.MusicResponsiveListItemRenderer != nil {
					if add(fromListItem(item.MusicResponsiveListItemRenderer)) {
						return items
					}
				}
			}
		}
		if sec.MusicResponsiveListItemRenderer != nil {
			if add(fromListItem(sec.MusicResponsiveListItemRenderer)) {
				return items
			}
		}
		if sec.ItemSectionRenderer != nil {
			for _, sub := range sec.ItemSectionRenderer.Contents {
				if sub.MusicResponsiveListItemRenderer != nil {
					if add(fromListItem(sub.MusicResponsiveListItemRenderer)) {
						return items
					}
				}
				if sub.MusicShelfRenderer != nil {
					for _, item := range sub.MusicShelfRenderer.Contents {
						if item.MusicResponsiveListItemRenderer != nil {
							if add(fromListItem(item.MusicResponsiveListItemRenderer)) {
								return items
							}
						}
					}
				}
			}
		}
	}
	return items
}

func extractSearchTracks(resp searchResponse, limit int) []model.Track {
	return extractSearchItems(
		resp,
		limit,
		func(tr model.Track) string { return tr.ID },
		cardToTrack,
		func(item *responsiveListItem) (model.Track, bool) {
			return listItemToTrack(item, nil)
		},
	)
}

func extractSearchCollections(resp searchResponse, tab catalog.SearchTab, limit int) []catalog.Collection {
	return extractSearchItems(
		resp,
		limit,
		func(c catalog.Collection) string { return c.ID },
		func(card *musicCardShelfRenderer) (catalog.Collection, bool) {
			return cardToCollection(card, tab)
		},
		func(item *responsiveListItem) (catalog.Collection, bool) {
			return listItemToCollection(item, tab)
		},
	)
}

func extractNextTracks(resp nextResponse) []nextCandidate {
	var out []nextCandidate
	for _, panel := range nextPanels(resp) {
		for _, item := range panel.Contents {
			vidRenderer := item.PlaylistPanelVideoRenderer
			if vidRenderer == nil && item.PlaylistPanelVideoWrapperRenderer != nil && item.PlaylistPanelVideoWrapperRenderer.PrimaryRenderer != nil {
				vidRenderer = item.PlaylistPanelVideoWrapperRenderer.PrimaryRenderer.PlaylistPanelVideoRenderer
			}
			if vidRenderer == nil {
				continue
			}
			if tr, ok := panelVideoToTrack(vidRenderer); ok {
				out = append(out, nextCandidate{track: tr, selected: vidRenderer.Selected})
			}
		}
	}
	return out
}

func extractAutomixEndpoint(resp nextResponse) (watchPlaylistEndpoint, bool) {
	for _, panel := range nextPanels(resp) {
		for _, item := range panel.Contents {
			if item.AutomixPreviewVideoRenderer == nil ||
				item.AutomixPreviewVideoRenderer.Content == nil ||
				item.AutomixPreviewVideoRenderer.Content.AutomixPlaylistVideoRenderer == nil ||
				item.AutomixPreviewVideoRenderer.Content.AutomixPlaylistVideoRenderer.NavigationEndpoint == nil ||
				item.AutomixPreviewVideoRenderer.Content.AutomixPlaylistVideoRenderer.NavigationEndpoint.WatchPlaylistEndpoint == nil {
				continue
			}
			ep := *item.AutomixPreviewVideoRenderer.Content.AutomixPlaylistVideoRenderer.NavigationEndpoint.WatchPlaylistEndpoint
			if ep.PlaylistID != "" {
				return ep, true
			}
		}
	}
	return watchPlaylistEndpoint{}, false
}

func filterRelatedTracks(candidates []nextCandidate, seedID string) []model.Track {
	if len(candidates) == 0 {
		return nil
	}
	out := make([]model.Track, 0, len(candidates))
	seen := map[string]struct{}{}
	if seedID != "" {
		seen[seedID] = struct{}{}
	}
	for _, c := range candidates {
		id := model.NormalizeTrackID(c.track.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		c.track.ID = id
		out = append(out, c.track)
	}
	return out
}

func selectTrackForID(candidates []nextCandidate, targetID string) (model.Track, bool) {
	if len(candidates) == 0 {
		return model.Track{}, false
	}
	for _, c := range candidates {
		if c.track.ID == targetID {
			return c.track, true
		}
	}
	for _, c := range candidates {
		if c.selected {
			return c.track, true
		}
	}
	return candidates[0].track, true
}

func extractBrowseTracks(resp browseResponse, browseID string) []model.Track {
	defaults := extractBrowseDefaults(resp, browseID)
	isAlbum := strings.HasPrefix(browseID, "MPREb_")

	var shelves []*musicShelfRenderer
	collectFromSections := func(secList *sectionListRenderer) {
		if secList == nil {
			return
		}
		for _, sec := range secList.Contents {
			if sec.MusicPlaylistShelfRenderer != nil {
				shelves = append(shelves, sec.MusicPlaylistShelfRenderer)
			}
			if sec.MusicShelfRenderer != nil {
				shelves = append(shelves, sec.MusicShelfRenderer)
			}
			if sec.ItemSectionRenderer != nil {
				for _, sub := range sec.ItemSectionRenderer.Contents {
					if sub.MusicPlaylistShelfRenderer != nil {
						shelves = append(shelves, sub.MusicPlaylistShelfRenderer)
					}
					if sub.MusicShelfRenderer != nil {
						shelves = append(shelves, sub.MusicShelfRenderer)
					}
				}
			}
		}
	}

	if resp.Contents.TwoColumnBrowseResultsRenderer != nil {
		if resp.Contents.TwoColumnBrowseResultsRenderer.SecondaryContents != nil {
			collectFromSections(resp.Contents.TwoColumnBrowseResultsRenderer.SecondaryContents.SectionListRenderer)
		}
		for _, tab := range resp.Contents.TwoColumnBrowseResultsRenderer.Tabs {
			if tab.TabRenderer != nil && tab.TabRenderer.Content != nil {
				collectFromSections(tab.TabRenderer.Content.SectionListRenderer)
			}
		}
	}
	if resp.Contents.SingleColumnBrowseResultsRenderer != nil {
		for _, tab := range resp.Contents.SingleColumnBrowseResultsRenderer.Tabs {
			if tab.TabRenderer != nil && tab.TabRenderer.Content != nil {
				collectFromSections(tab.TabRenderer.Content.SectionListRenderer)
			}
		}
	}

	var tracks []model.Track
	for _, shelf := range shelves {
		for _, item := range shelf.Contents {
			if item.MusicResponsiveListItemRenderer == nil {
				continue
			}
			var fallbackThumbs []thumbnailItem
			if isAlbum {
				fallbackThumbs = defaults.thumbs
			}
			tr, ok := listItemToTrack(item.MusicResponsiveListItemRenderer, fallbackThumbs)
			if !ok {
				continue
			}
			if tr.Artist == "" && defaults.artist != "" {
				tr.Artist = defaults.artist
			}
			if tr.Album == "" && isAlbum && defaults.album != "" {
				tr.Album = defaults.album
			}
			tracks = append(tracks, tr)
		}
	}
	return tracks
}

func extractBrowseDefaults(resp browseResponse, browseID string) browseDefaults {
	hdr := findBrowseHeader(resp)
	if hdr == nil {
		return browseDefaults{}
	}

	var out browseDefaults
	if strings.HasPrefix(browseID, "MPREb_") {
		out.album = joinRunsText(hdr.Title)
	}
	out.artist = joinRunsText(hdr.StraplineTextOne)
	if out.artist == "" && hdr.Subtitle != nil {
		meta := parseRunsMetadata(hdr.Subtitle.Runs, false)
		out.artist = meta.artist
	}
	out.thumbs = extractThumbnails(hdr.Thumbnail)
	return out
}

func extractArtistDetail(resp browseResponse, col catalog.Collection) catalog.CollectionDetail {
	updated := col
	updated.Kind = catalog.CollectionArtist
	if hdr := findBrowseHeader(resp); hdr != nil {
		if t := joinRunsText(hdr.Title); t != "" {
			updated.Title = t
		}
		if sub := joinRunsText(hdr.Subtitle); sub != "" && updated.Subtitle == "" {
			updated.Subtitle = sub
		}
		if u := pickBestThumbnailURL(extractThumbnails(hdr.Thumbnail)); u != "" && updated.ThumbnailURL == "" {
			updated.ThumbnailURL = u
		}
	}

	var sections []sectionItem
	collectSections := func(sl *sectionListRenderer) {
		if sl != nil {
			sections = append(sections, sl.Contents...)
		}
	}
	if resp.Contents.SingleColumnBrowseResultsRenderer != nil {
		for _, t := range resp.Contents.SingleColumnBrowseResultsRenderer.Tabs {
			if t.TabRenderer != nil && t.TabRenderer.Content != nil {
				collectSections(t.TabRenderer.Content.SectionListRenderer)
			}
		}
	}
	if resp.Contents.TwoColumnBrowseResultsRenderer != nil {
		if resp.Contents.TwoColumnBrowseResultsRenderer.SecondaryContents != nil {
			collectSections(resp.Contents.TwoColumnBrowseResultsRenderer.SecondaryContents.SectionListRenderer)
		}
		for _, t := range resp.Contents.TwoColumnBrowseResultsRenderer.Tabs {
			if t.TabRenderer != nil && t.TabRenderer.Content != nil {
				collectSections(t.TabRenderer.Content.SectionListRenderer)
			}
		}
	}

	var tracks []model.Track
	var albums []catalog.Collection
	seenTracks := make(map[string]struct{})
	seenAlbums := make(map[string]struct{})

	for _, sec := range sections {
		if sec.MusicShelfRenderer != nil {
			for _, item := range sec.MusicShelfRenderer.Contents {
				if item.MusicResponsiveListItemRenderer == nil {
					continue
				}
				if tr, ok := listItemToTrack(item.MusicResponsiveListItemRenderer, nil); ok {
					if _, dup := seenTracks[tr.ID]; !dup {
						seenTracks[tr.ID] = struct{}{}
						if tr.Artist == "" && updated.Title != "" {
							tr.Artist = updated.Title
						}
						tracks = append(tracks, tr)
					}
				}
			}
		}
		if sec.MusicCarouselShelfRenderer != nil {
			for _, item := range sec.MusicCarouselShelfRenderer.Contents {
				if item.MusicTwoRowItemRenderer != nil {
					if al, ok := twoRowToCollection(item.MusicTwoRowItemRenderer); ok {
						if _, dup := seenAlbums[al.ID]; !dup {
							seenAlbums[al.ID] = struct{}{}
							albums = append(albums, al)
						}
					}
				} else if item.MusicResponsiveListItemRenderer != nil {
					if tr, ok := listItemToTrack(item.MusicResponsiveListItemRenderer, nil); ok {
						if _, dup := seenTracks[tr.ID]; !dup {
							seenTracks[tr.ID] = struct{}{}
							tracks = append(tracks, tr)
						}
					}
				}
			}
		}
	}

	return catalog.CollectionDetail{
		Collection: updated,
		Tracks:     tracks,
		Albums:     albums,
	}
}

func cardToCollection(card *musicCardShelfRenderer, tab catalog.SearchTab) (catalog.Collection, bool) {
	if card == nil || card.OnTap == nil || card.OnTap.BrowseEndpoint == nil {
		return catalog.Collection{}, false
	}
	browseID := strings.TrimSpace(card.OnTap.BrowseEndpoint.BrowseID)
	if browseID == "" {
		return catalog.Collection{}, false
	}
	pageType := ""
	if card.OnTap.BrowseEndpoint.BrowseEndpointContextSupportedConfigs != nil &&
		card.OnTap.BrowseEndpoint.BrowseEndpointContextSupportedConfigs.BrowseEndpointContextMusicConfig != nil {
		pageType = card.OnTap.BrowseEndpoint.BrowseEndpointContextSupportedConfigs.BrowseEndpointContextMusicConfig.PageType
	}
	kind, ok := collectionKindFor(tab, pageType, browseID)
	if !ok {
		return catalog.Collection{}, false
	}
	title := joinRunsText(card.Title)
	if title == "" {
		title = browseID
	}
	return catalog.Collection{
		ID:           browseID,
		Kind:         kind,
		Title:        title,
		Subtitle:     joinRunsText(card.Subtitle),
		ThumbnailURL: pickBestThumbnailURL(extractThumbnails(card.Thumbnail)),
	}, true
}

func listItemToCollection(item *responsiveListItem, tab catalog.SearchTab) (catalog.Collection, bool) {
	if item == nil {
		return catalog.Collection{}, false
	}
	browseID, pageType := extractListItemBrowse(item)
	if browseID == "" {
		return catalog.Collection{}, false
	}
	kind, ok := collectionKindFor(tab, pageType, browseID)
	if !ok {
		return catalog.Collection{}, false
	}
	var title string
	if len(item.FlexColumns) > 0 && item.FlexColumns[0].MusicResponsiveListItemFlexColumnRenderer != nil {
		title = joinRunsText(item.FlexColumns[0].MusicResponsiveListItemFlexColumnRenderer.Text)
	}
	if title == "" {
		title = browseID
	}
	var subParts []string
	for i := 1; i < len(item.FlexColumns); i++ {
		col := item.FlexColumns[i].MusicResponsiveListItemFlexColumnRenderer
		if col == nil {
			continue
		}
		if s := joinRunsText(col.Text); s != "" {
			subParts = append(subParts, s)
		}
	}
	return catalog.Collection{
		ID:           browseID,
		Kind:         kind,
		Title:        title,
		Subtitle:     strings.Join(subParts, " • "),
		ThumbnailURL: pickBestThumbnailURL(extractThumbnails(item.Thumbnail)),
	}, true
}

func twoRowToCollection(item *twoRowItem) (catalog.Collection, bool) {
	if item == nil || item.NavigationEndpoint == nil || item.NavigationEndpoint.BrowseEndpoint == nil {
		return catalog.Collection{}, false
	}
	be := item.NavigationEndpoint.BrowseEndpoint
	browseID := strings.TrimSpace(be.BrowseID)
	if browseID == "" {
		return catalog.Collection{}, false
	}
	pageType := ""
	if be.BrowseEndpointContextSupportedConfigs != nil &&
		be.BrowseEndpointContextSupportedConfigs.BrowseEndpointContextMusicConfig != nil {
		pageType = be.BrowseEndpointContextSupportedConfigs.BrowseEndpointContextMusicConfig.PageType
	}
	kind, ok := collectionKindFor("", pageType, browseID)
	if !ok {
		return catalog.Collection{}, false
	}
	title := joinRunsText(item.Title)
	if title == "" {
		title = browseID
	}
	return catalog.Collection{
		ID:           browseID,
		Kind:         kind,
		Title:        title,
		Subtitle:     joinRunsText(item.Subtitle),
		ThumbnailURL: pickBestThumbnailURL(extractThumbnails(item.ThumbnailRenderer)),
	}, true
}

func collectionKindFor(tab catalog.SearchTab, pageType, browseID string) (catalog.CollectionKind, bool) {
	switch pageType {
	case "MUSIC_PAGE_TYPE_PLAYLIST":
		return catalog.CollectionPlaylist, true
	case "MUSIC_PAGE_TYPE_ALBUM":
		return catalog.CollectionAlbum, true
	case "MUSIC_PAGE_TYPE_ARTIST", "MUSIC_PAGE_TYPE_USER_CHANNEL":
		return catalog.CollectionArtist, true
	}
	switch {
	case strings.HasPrefix(browseID, "MPREb_"):
		return catalog.CollectionAlbum, true
	case strings.HasPrefix(browseID, "UC"):
		return catalog.CollectionArtist, true
	case strings.HasPrefix(browseID, "VL"), strings.HasPrefix(browseID, "PL"), strings.HasPrefix(browseID, "RD"):
		return catalog.CollectionPlaylist, true
	}
	switch tab {
	case catalog.TabPlaylists:
		return catalog.CollectionPlaylist, true
	case catalog.TabAlbums:
		return catalog.CollectionAlbum, true
	case catalog.TabArtists:
		return catalog.CollectionArtist, true
	}
	return "", false
}

func cardToTrack(card *musicCardShelfRenderer) (model.Track, bool) {
	if card == nil {
		return model.Track{}, false
	}
	var id string
	if card.OnTap != nil && card.OnTap.WatchEndpoint != nil {
		id = model.VideoID(card.OnTap.WatchEndpoint.VideoID)
	}
	if id == "" {
		id = watchVideoIDFromRuns(card.Title)
	}
	if id == "" && card.ThumbnailOverlay != nil {
		id = watchVideoIDFromOverlay(card.ThumbnailOverlay)
	}
	if id == "" {
		return model.Track{}, false
	}

	title := joinRunsText(card.Title)
	if title == "" {
		title = id
	}
	var meta parsedMeta
	if card.Subtitle != nil {
		meta = parseRunsMetadata(card.Subtitle.Runs, true)
	}

	return model.Track{
		ID:           id,
		Title:        title,
		Artist:       meta.artist,
		Album:        meta.album,
		Duration:     meta.duration,
		ThumbnailURL: pickThumbnail(extractThumbnails(card.Thumbnail), nil, id),
	}, true
}

func listItemToTrack(item *responsiveListItem, fallbackThumbs []thumbnailItem) (model.Track, bool) {
	if item == nil {
		return model.Track{}, false
	}

	id := extractListItemVideoID(item)
	if id == "" {
		return model.Track{}, false
	}

	var title string
	if len(item.FlexColumns) > 0 && item.FlexColumns[0].MusicResponsiveListItemFlexColumnRenderer != nil {
		title = joinRunsText(item.FlexColumns[0].MusicResponsiveListItemFlexColumnRenderer.Text)
	}
	if title == "" {
		title = id
	}

	var meta parsedMeta
	for _, col := range item.FixedColumns {
		if col.MusicResponsiveListItemFixedColumnRenderer == nil {
			continue
		}
		if d, ok := parseDurationText(joinRunsText(col.MusicResponsiveListItemFixedColumnRenderer.Text)); ok {
			meta.duration = d
			break
		}
	}

	for i := 1; i < len(item.FlexColumns); i++ {
		col := item.FlexColumns[i].MusicResponsiveListItemFlexColumnRenderer
		if col == nil || col.Text == nil {
			continue
		}
		colMeta := parseRunsMetadata(col.Text.Runs, true)
		if meta.artist == "" && colMeta.artist != "" {
			meta.artist = colMeta.artist
		}
		if meta.album == "" && colMeta.album != "" {
			meta.album = colMeta.album
		}
		if meta.duration == 0 && colMeta.duration > 0 {
			meta.duration = colMeta.duration
		}
	}

	return model.Track{
		ID:           id,
		Title:        title,
		Artist:       meta.artist,
		Album:        meta.album,
		Duration:     meta.duration,
		ThumbnailURL: pickThumbnail(extractThumbnails(item.Thumbnail), fallbackThumbs, id),
	}, true
}

func panelVideoToTrack(v *playlistPanelVideo) (model.Track, bool) {
	if v == nil {
		return model.Track{}, false
	}
	id := model.VideoID(v.VideoID)
	if id == "" && v.NavigationEndpoint != nil && v.NavigationEndpoint.WatchEndpoint != nil {
		id = model.VideoID(v.NavigationEndpoint.WatchEndpoint.VideoID)
	}
	if id == "" {
		return model.Track{}, false
	}

	title := joinRunsText(v.Title)
	if title == "" {
		title = id
	}

	var meta parsedMeta
	if v.LongBylineText != nil {
		meta = parseRunsMetadata(v.LongBylineText.Runs, true)
	}
	if shortArtist := joinRunsText(v.ShortBylineText); shortArtist != "" {
		meta.artist = shortArtist
	}
	if d, ok := parseDurationText(joinRunsText(v.LengthText)); ok {
		meta.duration = d
	}

	var thumbs []thumbnailItem
	if v.Thumbnail != nil {
		thumbs = v.Thumbnail.Thumbnails
	}

	return model.Track{
		ID:           id,
		Title:        title,
		Artist:       meta.artist,
		Album:        meta.album,
		Duration:     meta.duration,
		ThumbnailURL: pickThumbnail(thumbs, nil, id),
	}, true
}
