package ytmusic

import (
	"strings"

	"github.com/rroy-ar/ytm-wmp/internal/model"
)

// --- InnerTube JSON wire types ---

type innerTubeRequest struct {
	Context     innerTubeContext `json:"context"`
	Query       string           `json:"query,omitempty"`
	Params      string           `json:"params,omitempty"`
	VideoID     string           `json:"videoId,omitempty"`
	BrowseID    string           `json:"browseId,omitempty"`
	PlaylistID  string           `json:"playlistId,omitempty"`
	IsAudioOnly bool             `json:"isAudioOnly,omitempty"`
}

type innerTubeContext struct {
	Client innerTubeClient `json:"client"`
}

type innerTubeClient struct {
	ClientName    string `json:"clientName"`
	ClientVersion string `json:"clientVersion"`
	HL            string `json:"hl,omitempty"`
	GL            string `json:"gl,omitempty"`
}

type searchResponse struct {
	Contents struct {
		TabbedSearchResultsRenderer *struct {
			Tabs []tabHolder `json:"tabs"`
		} `json:"tabbedSearchResultsRenderer"`
		SectionListRenderer *sectionListRenderer `json:"sectionListRenderer"`
	} `json:"contents"`
}

func (r searchResponse) sections() []sectionItem {
	var sections []sectionItem
	if r.Contents.TabbedSearchResultsRenderer != nil {
		for _, tab := range r.Contents.TabbedSearchResultsRenderer.Tabs {
			if tab.TabRenderer == nil || tab.TabRenderer.Content == nil || tab.TabRenderer.Content.SectionListRenderer == nil {
				continue
			}
			sections = append(sections, tab.TabRenderer.Content.SectionListRenderer.Contents...)
		}
	}
	if r.Contents.SectionListRenderer != nil {
		sections = append(sections, r.Contents.SectionListRenderer.Contents...)
	}
	return sections
}

type browseResponse struct {
	Header   *browseHeader `json:"header"`
	Contents struct {
		TwoColumnBrowseResultsRenderer *struct {
			Tabs              []tabHolder `json:"tabs"`
			SecondaryContents *struct {
				SectionListRenderer *sectionListRenderer `json:"sectionListRenderer"`
			} `json:"secondaryContents"`
		} `json:"twoColumnBrowseResultsRenderer"`
		SingleColumnBrowseResultsRenderer *struct {
			Tabs []tabHolder `json:"tabs"`
		} `json:"singleColumnBrowseResultsRenderer"`
	} `json:"contents"`
}

type nextResponse struct {
	Contents struct {
		SingleColumnMusicWatchNextResultsRenderer *struct {
			TabbedRenderer *struct {
				WatchNextTabbedResultsRenderer *struct {
					Tabs []tabHolder `json:"tabs"`
				} `json:"watchNextTabbedResultsRenderer"`
			} `json:"tabbedRenderer"`
			Playlist *struct {
				PlaylistPanelRenderer *playlistPanelRenderer `json:"playlistPanelRenderer"`
			} `json:"playlist"`
		} `json:"singleColumnMusicWatchNextResultsRenderer"`
	} `json:"contents"`
}

type tabHolder struct {
	TabRenderer *struct {
		Content *struct {
			SectionListRenderer *sectionListRenderer `json:"sectionListRenderer"`
			MusicQueueRenderer  *struct {
				Content *struct {
					PlaylistPanelRenderer *playlistPanelRenderer `json:"playlistPanelRenderer"`
				} `json:"content"`
			} `json:"musicQueueRenderer"`
		} `json:"content"`
	} `json:"tabRenderer"`
}

type sectionListRenderer struct {
	Contents []sectionItem `json:"contents"`
}

type sectionItem struct {
	MusicShelfRenderer              *musicShelfRenderer         `json:"musicShelfRenderer"`
	MusicPlaylistShelfRenderer      *musicShelfRenderer         `json:"musicPlaylistShelfRenderer"`
	MusicCarouselShelfRenderer      *musicCarouselShelfRenderer `json:"musicCarouselShelfRenderer"`
	MusicCardShelfRenderer          *musicCardShelfRenderer     `json:"musicCardShelfRenderer"`
	MusicResponsiveHeaderRenderer   *responsiveHeader           `json:"musicResponsiveHeaderRenderer"`
	MusicEditablePlaylistDetailHdr  *editablePlaylistHeader     `json:"musicEditablePlaylistDetailHeaderRenderer"`
	MusicDetailHeaderRenderer       *responsiveHeader           `json:"musicDetailHeaderRenderer"`
	ItemSectionRenderer             *sectionListRenderer        `json:"itemSectionRenderer"`
	MusicResponsiveListItemRenderer *responsiveListItem         `json:"musicResponsiveListItemRenderer"`
}

type browseHeader struct {
	MusicResponsiveHeaderRenderer             *responsiveHeader       `json:"musicResponsiveHeaderRenderer"`
	MusicEditablePlaylistDetailHeaderRenderer *editablePlaylistHeader `json:"musicEditablePlaylistDetailHeaderRenderer"`
	MusicDetailHeaderRenderer                 *responsiveHeader       `json:"musicDetailHeaderRenderer"`
	MusicImmersiveHeaderRenderer              *responsiveHeader       `json:"musicImmersiveHeaderRenderer"`
	MusicVisualHeaderRenderer                 *responsiveHeader       `json:"musicVisualHeaderRenderer"`
}

type musicCarouselShelfRenderer struct {
	Header *struct {
		MusicCarouselShelfBasicHeaderRenderer *struct {
			Title *textRuns `json:"title"`
		} `json:"musicCarouselShelfBasicHeaderRenderer"`
	} `json:"header"`
	Contents []carouselItem `json:"contents"`
}

type carouselItem struct {
	MusicTwoRowItemRenderer         *twoRowItem         `json:"musicTwoRowItemRenderer"`
	MusicResponsiveListItemRenderer *responsiveListItem `json:"musicResponsiveListItemRenderer"`
}

type twoRowItem struct {
	Title              *textRuns           `json:"title"`
	Subtitle           *textRuns           `json:"subtitle"`
	ThumbnailRenderer  *thumbnailHolder    `json:"thumbnailRenderer"`
	NavigationEndpoint *navigationEndpoint `json:"navigationEndpoint"`
}

type editablePlaylistHeader struct {
	Header *struct {
		MusicResponsiveHeaderRenderer *responsiveHeader `json:"musicResponsiveHeaderRenderer"`
	} `json:"header"`
}

type responsiveHeader struct {
	Title            *textRuns        `json:"title"`
	StraplineTextOne *textRuns        `json:"straplineTextOne"`
	Subtitle         *textRuns        `json:"subtitle"`
	Thumbnail        *thumbnailHolder `json:"thumbnail"`
}

type musicShelfRenderer struct {
	Contents []shelfItem `json:"contents"`
}

type musicCardShelfRenderer struct {
	Title            *textRuns           `json:"title"`
	Subtitle         *textRuns           `json:"subtitle"`
	Thumbnail        *thumbnailHolder    `json:"thumbnail"`
	OnTap            *navigationEndpoint `json:"onTap"`
	ThumbnailOverlay *overlayHolder      `json:"thumbnailOverlay"`
	Contents         []shelfItem         `json:"contents"`
}

type shelfItem struct {
	MusicResponsiveListItemRenderer *responsiveListItem `json:"musicResponsiveListItemRenderer"`
}

type responsiveListItem struct {
	PlaylistItemData   *playlistItemData   `json:"playlistItemData"`
	NavigationEndpoint *navigationEndpoint `json:"navigationEndpoint"`
	Overlay            *overlayHolder      `json:"overlay"`
	Thumbnail          *thumbnailHolder    `json:"thumbnail"`
	FlexColumns        []flexColumnHolder  `json:"flexColumns"`
	FixedColumns       []fixedColumnHolder `json:"fixedColumns"`
}

type playlistItemData struct {
	VideoID string `json:"videoId"`
}

type overlayHolder struct {
	MusicItemThumbnailOverlayRenderer *struct {
		Content *struct {
			MusicPlayButtonRenderer *struct {
				PlayNavigationEndpoint *navigationEndpoint `json:"playNavigationEndpoint"`
			} `json:"musicPlayButtonRenderer"`
		} `json:"content"`
	} `json:"musicItemThumbnailOverlayRenderer"`
}

type flexColumnHolder struct {
	MusicResponsiveListItemFlexColumnRenderer *columnTextRenderer `json:"musicResponsiveListItemFlexColumnRenderer"`
}

type fixedColumnHolder struct {
	MusicResponsiveListItemFixedColumnRenderer *columnTextRenderer `json:"musicResponsiveListItemFixedColumnRenderer"`
}

type columnTextRenderer struct {
	Text *textRuns `json:"text"`
}

type playlistPanelRenderer struct {
	Contents []playlistPanelItem `json:"contents"`
}

type playlistPanelItem struct {
	PlaylistPanelVideoRenderer        *playlistPanelVideo `json:"playlistPanelVideoRenderer"`
	PlaylistPanelVideoWrapperRenderer *struct {
		PrimaryRenderer *struct {
			PlaylistPanelVideoRenderer *playlistPanelVideo `json:"playlistPanelVideoRenderer"`
		} `json:"primaryRenderer"`
	} `json:"playlistPanelVideoWrapperRenderer"`
	AutomixPreviewVideoRenderer *struct {
		Content *struct {
			AutomixPlaylistVideoRenderer *struct {
				NavigationEndpoint *struct {
					WatchPlaylistEndpoint *watchPlaylistEndpoint `json:"watchPlaylistEndpoint"`
				} `json:"navigationEndpoint"`
			} `json:"automixPlaylistVideoRenderer"`
		} `json:"content"`
	} `json:"automixPreviewVideoRenderer"`
}

type watchPlaylistEndpoint struct {
	PlaylistID string `json:"playlistId"`
	Params     string `json:"params"`
}

type playlistPanelVideo struct {
	VideoID            string              `json:"videoId"`
	Title              *textRuns           `json:"title"`
	ShortBylineText    *textRuns           `json:"shortBylineText"`
	LongBylineText     *textRuns           `json:"longBylineText"`
	LengthText         *textRuns           `json:"lengthText"`
	Thumbnail          *thumbnailList      `json:"thumbnail"`
	NavigationEndpoint *navigationEndpoint `json:"navigationEndpoint"`
	Selected           bool                `json:"selected"`
}

type textRuns struct {
	Runs []textRun `json:"runs"`
}

type textRun struct {
	Text               string              `json:"text"`
	NavigationEndpoint *navigationEndpoint `json:"navigationEndpoint"`
}

type navigationEndpoint struct {
	WatchEndpoint *struct {
		VideoID string `json:"videoId"`
	} `json:"watchEndpoint"`
	BrowseEndpoint *struct {
		BrowseID                              string `json:"browseId"`
		BrowseEndpointContextSupportedConfigs *struct {
			BrowseEndpointContextMusicConfig *struct {
				PageType string `json:"pageType"`
			} `json:"browseEndpointContextMusicConfig"`
		} `json:"browseEndpointContextSupportedConfigs"`
	} `json:"browseEndpoint"`
}

type thumbnailHolder struct {
	MusicThumbnailRenderer *struct {
		Thumbnail *thumbnailList `json:"thumbnail"`
	} `json:"musicThumbnailRenderer"`
	CroppedSquareThumbnailRenderer *struct {
		Thumbnail *thumbnailList `json:"thumbnail"`
	} `json:"croppedSquareThumbnailRenderer"`
}

type thumbnailList struct {
	Thumbnails []thumbnailItem `json:"thumbnails"`
}

type thumbnailItem struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type nextCandidate struct {
	track    model.Track
	selected bool
}

type browseDefaults struct {
	album  string
	artist string
	thumbs []thumbnailItem
}

func nextPanels(resp nextResponse) []*playlistPanelRenderer {
	var panels []*playlistPanelRenderer
	sc := resp.Contents.SingleColumnMusicWatchNextResultsRenderer
	if sc == nil {
		return nil
	}
	if sc.TabbedRenderer != nil && sc.TabbedRenderer.WatchNextTabbedResultsRenderer != nil {
		for _, tab := range sc.TabbedRenderer.WatchNextTabbedResultsRenderer.Tabs {
			if tab.TabRenderer == nil || tab.TabRenderer.Content == nil || tab.TabRenderer.Content.MusicQueueRenderer == nil {
				continue
			}
			mq := tab.TabRenderer.Content.MusicQueueRenderer
			if mq.Content != nil && mq.Content.PlaylistPanelRenderer != nil {
				panels = append(panels, mq.Content.PlaylistPanelRenderer)
			}
		}
	}
	if sc.Playlist != nil && sc.Playlist.PlaylistPanelRenderer != nil {
		panels = append(panels, sc.Playlist.PlaylistPanelRenderer)
	}
	return panels
}

func findBrowseHeader(resp browseResponse) *responsiveHeader {
	if resp.Header != nil {
		switch {
		case resp.Header.MusicResponsiveHeaderRenderer != nil:
			return resp.Header.MusicResponsiveHeaderRenderer
		case resp.Header.MusicEditablePlaylistDetailHeaderRenderer != nil && resp.Header.MusicEditablePlaylistDetailHeaderRenderer.Header != nil:
			return resp.Header.MusicEditablePlaylistDetailHeaderRenderer.Header.MusicResponsiveHeaderRenderer
		case resp.Header.MusicDetailHeaderRenderer != nil:
			return resp.Header.MusicDetailHeaderRenderer
		case resp.Header.MusicImmersiveHeaderRenderer != nil:
			return resp.Header.MusicImmersiveHeaderRenderer
		case resp.Header.MusicVisualHeaderRenderer != nil:
			return resp.Header.MusicVisualHeaderRenderer
		}
	}
	if resp.Contents.TwoColumnBrowseResultsRenderer != nil {
		for _, tab := range resp.Contents.TwoColumnBrowseResultsRenderer.Tabs {
			if tab.TabRenderer == nil || tab.TabRenderer.Content == nil || tab.TabRenderer.Content.SectionListRenderer == nil {
				continue
			}
			for _, sec := range tab.TabRenderer.Content.SectionListRenderer.Contents {
				switch {
				case sec.MusicResponsiveHeaderRenderer != nil:
					return sec.MusicResponsiveHeaderRenderer
				case sec.MusicEditablePlaylistDetailHdr != nil && sec.MusicEditablePlaylistDetailHdr.Header != nil:
					return sec.MusicEditablePlaylistDetailHdr.Header.MusicResponsiveHeaderRenderer
				case sec.MusicDetailHeaderRenderer != nil:
					return sec.MusicDetailHeaderRenderer
				}
			}
		}
	}
	return nil
}

func extractThumbnails(h *thumbnailHolder) []thumbnailItem {
	if h == nil {
		return nil
	}
	if h.MusicThumbnailRenderer != nil && h.MusicThumbnailRenderer.Thumbnail != nil {
		return h.MusicThumbnailRenderer.Thumbnail.Thumbnails
	}
	if h.CroppedSquareThumbnailRenderer != nil && h.CroppedSquareThumbnailRenderer.Thumbnail != nil {
		return h.CroppedSquareThumbnailRenderer.Thumbnail.Thumbnails
	}
	return nil
}

func extractListItemVideoID(item *responsiveListItem) string {
	if item.PlaylistItemData != nil {
		if id := model.VideoID(item.PlaylistItemData.VideoID); id != "" {
			return id
		}
	}
	if id := watchVideoIDFromOverlay(item.Overlay); id != "" {
		return id
	}
	if item.NavigationEndpoint != nil && item.NavigationEndpoint.WatchEndpoint != nil {
		if id := model.VideoID(item.NavigationEndpoint.WatchEndpoint.VideoID); id != "" {
			return id
		}
	}
	for _, col := range item.FlexColumns {
		if col.MusicResponsiveListItemFlexColumnRenderer == nil {
			continue
		}
		if id := watchVideoIDFromRuns(col.MusicResponsiveListItemFlexColumnRenderer.Text); id != "" {
			return id
		}
	}
	return ""
}

func watchVideoIDFromOverlay(o *overlayHolder) string {
	if o == nil || o.MusicItemThumbnailOverlayRenderer == nil ||
		o.MusicItemThumbnailOverlayRenderer.Content == nil ||
		o.MusicItemThumbnailOverlayRenderer.Content.MusicPlayButtonRenderer == nil {
		return ""
	}
	ep := o.MusicItemThumbnailOverlayRenderer.Content.MusicPlayButtonRenderer.PlayNavigationEndpoint
	if ep != nil && ep.WatchEndpoint != nil {
		return model.VideoID(ep.WatchEndpoint.VideoID)
	}
	return ""
}

func watchVideoIDFromRuns(tr *textRuns) string {
	if tr == nil {
		return ""
	}
	for _, r := range tr.Runs {
		if r.NavigationEndpoint != nil && r.NavigationEndpoint.WatchEndpoint != nil {
			if id := model.VideoID(r.NavigationEndpoint.WatchEndpoint.VideoID); id != "" {
				return id
			}
		}
	}
	return ""
}

func extractListItemBrowse(item *responsiveListItem) (browseID, pageType string) {
	if item.NavigationEndpoint != nil && item.NavigationEndpoint.BrowseEndpoint != nil {
		be := item.NavigationEndpoint.BrowseEndpoint
		if be.BrowseEndpointContextSupportedConfigs != nil &&
			be.BrowseEndpointContextSupportedConfigs.BrowseEndpointContextMusicConfig != nil {
			pageType = be.BrowseEndpointContextSupportedConfigs.BrowseEndpointContextMusicConfig.PageType
		}
		return strings.TrimSpace(be.BrowseID), pageType
	}
	for _, col := range item.FlexColumns {
		if col.MusicResponsiveListItemFlexColumnRenderer == nil || col.MusicResponsiveListItemFlexColumnRenderer.Text == nil {
			continue
		}
		for _, r := range col.MusicResponsiveListItemFlexColumnRenderer.Text.Runs {
			pt, bid := runBrowseTarget(r)
			if bid != "" {
				return strings.TrimSpace(bid), pt
			}
		}
	}
	return "", ""
}
