package playback

import (
	"math/rand/v2"
	"sort"
	"strings"

	"github.com/rroy-ar/ytm-wmp/internal/model"
)

const maxHistory = 256

// queue owns the track list, current index, play history, and shuffle bag.
// It is used exclusively from the actor goroutine.
type queue struct {
	tracks     []model.Track
	cachedCopy []model.Track
	rev        uint64
	index      int
	history    []int
	shuffle    bool
	repeat     RepeatMode
	bag        []int
	intn       func(int) int
}

func newQueue(intn func(int) int) *queue {
	if intn == nil {
		intn = rand.IntN
	}
	return &queue{
		index: -1,
		intn:  intn,
	}
}

func (q *queue) invalidateCopy() {
	q.rev++
	q.cachedCopy = nil
}

func (q *queue) Rev() uint64 { return q.rev }

func (q *queue) Set(tracks []model.Track, index int) {
	q.tracks = append([]model.Track(nil), tracks...)
	q.history = nil
	q.bag = nil
	q.invalidateCopy()

	if len(q.tracks) == 0 {
		q.index = -1
		return
	}
	if index < 0 || index >= len(q.tracks) {
		index = 0
	}
	q.index = index
	if q.shuffle {
		q.rebuildBag(q.index)
	}
}

func (q *queue) Enqueue(tracks []model.Track) {
	if len(tracks) == 0 {
		return
	}
	oldLen := len(q.tracks)
	q.tracks = append(q.tracks, tracks...)
	q.invalidateCopy()

	if q.index < 0 {
		q.index = 0
		if q.shuffle {
			q.rebuildBag(q.index)
		}
		return
	}

	if q.shuffle {
		for idx := oldLen; idx < len(q.tracks); idx++ {
			pos := q.intn(len(q.bag) + 1)
			q.bag = append(q.bag, 0)
			copy(q.bag[pos+1:], q.bag[pos:])
			q.bag[pos] = idx
		}
	}
}

func (q *queue) SetShuffle(enabled bool) {
	if q.shuffle == enabled {
		return
	}
	q.shuffle = enabled
	if !enabled {
		q.bag = nil
		return
	}
	q.rebuildBag(q.index)
}

func (q *queue) SetRepeat(mode RepeatMode) {
	q.repeat = mode
}

func (q *queue) Current() (model.Track, bool) {
	if q.index < 0 || q.index >= len(q.tracks) {
		return model.Track{}, false
	}
	return q.tracks[q.index], true
}

func (q *queue) Select(index int) bool {
	if index < 0 || index >= len(q.tracks) {
		return false
	}
	if q.index >= 0 && q.index != index {
		q.pushHistory(q.index)
	}
	q.index = index
	if q.shuffle {
		q.removeFromBag(index)
	}
	return true
}

func (q *queue) nextIndex(allowRefill bool) (int, bool) {
	if len(q.tracks) == 0 {
		return -1, false
	}
	if q.shuffle {
		if len(q.bag) == 0 {
			if q.repeat != RepeatAll {
				return -1, false
			}
			if !allowRefill {
				return 0, true
			}
			q.refillBagAvoiding(q.index)
		}
		if len(q.bag) == 0 {
			return -1, false
		}
		return q.bag[0], true
	}
	if q.index+1 < len(q.tracks) {
		return q.index + 1, true
	}
	if q.repeat == RepeatAll {
		return 0, true
	}
	return -1, false
}

// Next advances to the next track for a manual Next command.
func (q *queue) Next() bool {
	nextIdx, ok := q.nextIndex(true)
	if !ok {
		return false
	}
	if q.shuffle && len(q.bag) > 0 {
		q.bag = q.bag[1:]
	}
	if q.index >= 0 {
		q.pushHistory(q.index)
	}
	q.index = nextIdx
	return true
}

// AutoAdvance advances after a track reaches natural EOF.
func (q *queue) AutoAdvance() bool {
	if len(q.tracks) == 0 {
		return false
	}
	if q.repeat == RepeatOne {
		return q.index >= 0 && q.index < len(q.tracks)
	}
	return q.Next()
}

// PeekNext returns the track that AutoAdvance would play next without advancing
// the queue cursor. On RepeatAll shuffle wrap, it prepares the next bag so
// prefetch matches the subsequent Next call.
func (q *queue) PeekNext() (model.Track, bool) {
	if q.repeat == RepeatOne {
		return model.Track{}, false
	}
	nextIdx, ok := q.nextIndex(true)
	if !ok {
		return model.Track{}, false
	}
	return q.tracks[nextIdx], true
}

// PeekAutoAdvance returns the track that AutoAdvance would select, including the
// current one with RepeatOne.
func (q *queue) PeekAutoAdvance() (model.Track, bool) {
	if q.repeat == RepeatOne {
		return q.Current()
	}
	return q.PeekNext()
}

// CanGoNext reports whether a manual Next command would advance (or trigger autoplay)
// without mutating the queue or shuffle bag.
func (q *queue) CanGoNext(autoplay bool) bool {
	if len(q.tracks) == 0 {
		return false
	}
	if autoplay {
		return true
	}
	_, ok := q.nextIndex(false)
	return ok
}

// Prev steps back through history, or to the previous index when history is empty.
func (q *queue) Prev() bool {
	if len(q.tracks) == 0 {
		return false
	}
	for len(q.history) > 0 {
		prev := q.history[len(q.history)-1]
		q.history = q.history[:len(q.history)-1]
		if prev >= 0 && prev < len(q.tracks) && prev != q.index {
			q.index = prev
			return true
		}
	}
	if q.shuffle {
		return false
	}
	if q.index > 0 {
		q.index--
		return true
	}
	if q.repeat == RepeatAll {
		q.index = len(q.tracks) - 1
		return true
	}
	return false
}

func (q *queue) TracksCopy() []model.Track {
	if len(q.tracks) == 0 {
		return nil
	}
	if q.cachedCopy == nil {
		q.cachedCopy = append([]model.Track(nil), q.tracks...)
	}
	return q.cachedCopy
}

func (q *queue) IDSet() map[string]struct{} {
	set := make(map[string]struct{}, len(q.tracks))
	for _, tr := range q.tracks {
		if id := model.NormalizeTrackID(tr.ID); id != "" {
			set[id] = struct{}{}
		}
	}
	return set
}

func (q *queue) RecentIDs(curID string, limit int) map[string]struct{} {
	recent := make(map[string]struct{}, limit+1)
	if normCur := model.NormalizeTrackID(curID); normCur != "" {
		recent[normCur] = struct{}{}
	}
	for i := len(q.history) - 1; i >= 0 && len(recent) < limit; i-- {
		idx := q.history[i]
		if idx >= 0 && idx < len(q.tracks) {
			if id := model.NormalizeTrackID(q.tracks[idx].ID); id != "" {
				recent[id] = struct{}{}
			}
		}
	}
	return recent
}

func (q *queue) Index() int    { return q.index }
func (q *queue) Len() int      { return len(q.tracks) }
func (q *queue) Shuffle() bool { return q.shuffle }
func (q *queue) Repeat() RepeatMode {
	return q.repeat
}

func (q *queue) applyRemap(next []model.Track, oldToNew []int, resetCursor bool) {
	oldLen := len(oldToNew)
	q.tracks = next
	q.invalidateCopy()

	if len(q.tracks) == 0 {
		q.index = -1
		q.history = nil
		q.bag = nil
		return
	}

	if resetCursor {
		if q.index >= 0 && q.index < oldLen {
			nextCur := -1
			for i := q.index + 1; i < oldLen; i++ {
				if oldToNew[i] >= 0 {
					nextCur = oldToNew[i]
					break
				}
			}
			if nextCur < 0 {
				nextCur = len(q.tracks) - 1
			}
			q.index = nextCur
		}
	} else if q.index >= 0 && q.index < oldLen {
		q.index = oldToNew[q.index]
	}

	if len(q.history) > 0 {
		nextHist := q.history[:0]
		for _, h := range q.history {
			if h >= 0 && h < oldLen && oldToNew[h] >= 0 {
				mapped := oldToNew[h]
				if len(nextHist) == 0 || nextHist[len(nextHist)-1] != mapped {
					nextHist = append(nextHist, mapped)
				}
			}
		}
		if len(nextHist) == 0 {
			q.history = nil
		} else {
			q.history = nextHist
		}
	}

	if q.shuffle && len(q.bag) > 0 {
		nextBag := q.bag[:0]
		for _, b := range q.bag {
			if b >= 0 && b < oldLen && oldToNew[b] >= 0 && oldToNew[b] != q.index {
				nextBag = append(nextBag, oldToNew[b])
			}
		}
		q.bag = nextBag
	}
}

// Remove deletes tracks at indices, remapping the current cursor, history, and
// shuffle bag. It reports whether anything changed and whether the active track
// at q.index was removed.
func (q *queue) Remove(indices []int) (changed, currentRemoved bool) {
	if len(indices) == 0 || len(q.tracks) == 0 {
		return false, false
	}
	removeSet := make(map[int]bool, len(indices))
	for _, idx := range indices {
		if idx >= 0 && idx < len(q.tracks) {
			removeSet[idx] = true
		}
	}
	if len(removeSet) == 0 {
		return false, false
	}

	oldLen := len(q.tracks)
	newIdx := make([]int, oldLen)
	kept := make([]model.Track, 0, oldLen-len(removeSet))
	for i, tr := range q.tracks {
		if removeSet[i] {
			newIdx[i] = -1
			continue
		}
		newIdx[i] = len(kept)
		kept = append(kept, tr)
	}
	currentRemoved = q.index >= 0 && q.index < oldLen && removeSet[q.index]
	q.applyRemap(kept, newIdx, currentRemoved)
	return true, currentRemoved
}

// MoveTracks moves the tracks at indices (preserving their relative order) to
// insertion slot target (0..len(tracks)) in the pre-move queue while keeping the
// active track, history, and shuffle bag mapped to their new positions.
func (q *queue) MoveTracks(indices []int, target int) bool {
	n := len(q.tracks)
	if n < 2 || len(indices) == 0 {
		return false
	}
	if target < 0 {
		target = 0
	} else if target > n {
		target = n
	}

	moveSet := make([]bool, n)
	moveCount := 0
	beforeTarget := 0
	for _, idx := range indices {
		if idx >= 0 && idx < n && !moveSet[idx] {
			moveSet[idx] = true
			moveCount++
			if idx < target {
				beforeTarget++
			}
		}
	}
	if moveCount == 0 || moveCount == n {
		return false
	}

	insertAt := target - beforeTarget
	nextTracks := make([]model.Track, n)
	oldToNew := make([]int, n)

	// Place kept items before insertAt, then moved items, then kept items after.
	keptBefore := 0
	movedOut := insertAt
	keptAfter := insertAt + moveCount
	changed := false
	for i, tr := range q.tracks {
		var newPos int
		if moveSet[i] {
			newPos = movedOut
			movedOut++
		} else if keptBefore < insertAt {
			newPos = keptBefore
			keptBefore++
		} else {
			newPos = keptAfter
			keptAfter++
		}
		if newPos != i {
			changed = true
		}
		nextTracks[newPos] = tr
		oldToNew[i] = newPos
	}
	if !changed {
		return false
	}

	q.applyRemap(nextTracks, oldToNew, false)
	return true
}

// SortByTitle sorts queue tracks alphabetically by Artist then Title while
// keeping the active track, history, and shuffle bag mapped to their new indices.
func (q *queue) SortByTitle() bool {
	n := len(q.tracks)
	if n < 2 {
		return false
	}
	type sortItem struct {
		track model.Track
		key   string
		old   int
	}
	items := make([]sortItem, n)
	for i, tr := range q.tracks {
		items[i] = sortItem{
			track: tr,
			key:   strings.ToLower(trackSortKey(tr)),
			old:   i,
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].key < items[j].key
	})

	changed := false
	for i, it := range items {
		if it.old != i {
			changed = true
			break
		}
	}
	if !changed {
		return false
	}

	nextTracks := make([]model.Track, n)
	oldToNew := make([]int, n)
	for i, it := range items {
		nextTracks[i] = it.track
		oldToNew[it.old] = i
	}
	q.applyRemap(nextTracks, oldToNew, false)
	return true
}

func trackSortKey(tr model.Track) string {
	title := tr.Title
	if title == "" {
		title = tr.ID
	}
	if tr.Artist == "" {
		return title
	}
	return tr.Artist + " - " + title
}

// UpdateTrack enriches matching tracks in the queue with non-empty metadata
// fields from meta and reports whether any track changed.
func (q *queue) UpdateTrack(meta model.Track) bool {
	normMeta := model.NormalizeTrackID(meta.ID)
	if normMeta == "" {
		return false
	}
	changed := false
	for i := range q.tracks {
		if !tracksMatchID(q.tracks[i].ID, normMeta) {
			continue
		}
		if mergeTrackMetadata(&q.tracks[i], meta) {
			changed = true
		}
	}
	if changed {
		q.invalidateCopy()
	}
	return changed
}

func tracksMatchID(existingID, normMetaID string) bool {
	return normMetaID != "" && model.NormalizeTrackID(existingID) == normMetaID
}

func mergeTrackMetadata(dst *model.Track, src model.Track) bool {
	changed := false
	if src.Title != "" && dst.Title != src.Title {
		dst.Title = src.Title
		changed = true
	}
	if src.Artist != "" && dst.Artist != src.Artist {
		dst.Artist = src.Artist
		changed = true
	}
	if src.Album != "" && dst.Album != src.Album {
		dst.Album = src.Album
		changed = true
	}
	if src.Duration > 0 && dst.Duration != src.Duration {
		dst.Duration = src.Duration
		changed = true
	}
	if src.ThumbnailURL != "" && dst.ThumbnailURL != src.ThumbnailURL {
		dst.ThumbnailURL = src.ThumbnailURL
		changed = true
	}
	return changed
}

func (q *queue) pushHistory(idx int) {
	q.history = append(q.history, idx)
	if len(q.history) > maxHistory {
		copy(q.history, q.history[len(q.history)-maxHistory:])
		q.history = q.history[:maxHistory]
	}
}

func (q *queue) rebuildBag(exclude int) {
	q.bag = make([]int, 0, len(q.tracks))
	for i := range q.tracks {
		if i == exclude {
			continue
		}
		q.bag = append(q.bag, i)
	}
	q.shuffleSlice(q.bag)
}

// refillBagAvoiding builds a fresh full-cycle shuffle bag while ensuring the
// just-played track does not appear first when more than one track exists.
func (q *queue) refillBagAvoiding(last int) {
	q.rebuildBag(last)
	if last >= 0 && last < len(q.tracks) {
		if len(q.bag) == 0 {
			q.bag = append(q.bag, last)
			return
		}
		// Insert last at a non-zero index so it stays in this cycle without
		// playing twice in a row.
		pos := 1 + q.intn(len(q.bag))
		q.bag = append(q.bag, 0)
		copy(q.bag[pos+1:], q.bag[pos:])
		q.bag[pos] = last
	}
}

func (q *queue) removeFromBag(target int) {
	for i, idx := range q.bag {
		if idx == target {
			q.bag = append(q.bag[:i], q.bag[i+1:]...)
			return
		}
	}
}

func (q *queue) shuffleSlice(s []int) {
	for i := len(s) - 1; i > 0; i-- {
		j := q.intn(i + 1)
		s[i], s[j] = s[j], s[i]
	}
}
