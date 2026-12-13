package ui

import (
	"image"
	"image/color"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

const (
	listDragThresholdPx     = 4
	listDragAutoScrollTicks = 6
	listDragFastScrollTicks = 3
)

type listDragState struct {
	armed      bool
	active     bool
	canceled   bool
	pressRow   int
	pressY     int
	target     int
	queueLen   int
	queueRev   uint64
	scrollTick int
	indices    []int
}

func newListDragState() listDragState {
	return listDragState{
		pressRow: -1,
		target:   -1,
	}
}

func (d *listDragState) clear() {
	d.armed = false
	d.active = false
	d.pressRow = -1
	d.pressY = 0
	d.target = -1
	d.queueLen = 0
	d.queueRev = 0
	d.scrollTick = 0
	d.indices = d.indices[:0]
}

func (d *listDragState) cancel(pointerPressed bool) bool {
	if !d.armed && !d.active {
		return false
	}
	if pointerPressed {
		d.canceled = true
	}
	d.clear()
	return true
}

func (d *listDragState) contains(idx int) bool {
	for _, dragged := range d.indices {
		if dragged == idx {
			return true
		}
	}
	return false
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func listDropTarget(listTop, cy, rowHeight, visibleRows, scroll, qLen int) int {
	if qLen <= 0 {
		return 0
	}
	relY := cy - listTop
	rowSlot := 0
	if relY > 0 {
		rowSlot = (relY + rowHeight/2) / rowHeight
	}
	if rowSlot > visibleRows {
		rowSlot = visibleRows
	}
	target := scroll + rowSlot
	if target < 0 {
		return 0
	}
	if target > qLen {
		return qLen
	}
	return target
}

func listDropResult(indices []int, target, qLen int) (insertAt int, changed bool) {
	if qLen < 2 || len(indices) == 0 || len(indices) >= qLen {
		return 0, false
	}
	if target < 0 {
		target = 0
	} else if target > qLen {
		target = qLen
	}
	beforeTarget := 0
	for _, idx := range indices {
		if idx < target {
			beforeTarget++
		}
	}
	insertAt = target - beforeTarget
	maxInsert := qLen - len(indices)
	if insertAt < 0 {
		insertAt = 0
	} else if insertAt > maxInsert {
		insertAt = maxInsert
	}
	for i, idx := range indices {
		if idx != insertAt+i {
			return insertAt, true
		}
	}
	return insertAt, false
}

type listDragParams struct {
	listTop       int
	listBottom    int
	rowHeight     int
	visibleRows   int
	scroll        int
	maxScroll     int
	queueLen      int
	queueRev      uint64
	allowStart    bool
	blocked       bool
	pressed       bool
	justPressed   bool
	windowFocused bool
	cursorY       int
	hoveredRow    int
	onActivate    func(pressRow int) []int
	onScroll      func(delta int) int
	onDrop        func(indices []int, target, pressRow, insertAt int)
}

func (d *listDragState) update(p listDragParams) (suppressClick bool) {
	if !p.pressed {
		if d.canceled {
			d.canceled = false
			d.clear()
			return true
		}
		if d.active {
			if p.queueLen == d.queueLen && p.queueRev == d.queueRev && len(d.indices) > 0 {
				insertAt, changed := listDropResult(d.indices, d.target, p.queueLen)
				if changed && p.onDrop != nil {
					p.onDrop(d.indices, d.target, d.pressRow, insertAt)
				}
			}
			d.clear()
			return true
		}
		if d.armed {
			d.clear()
		}
		return false
	}

	if p.blocked || d.canceled {
		return false
	}
	if !p.windowFocused {
		if d.armed || d.active {
			d.clear()
		}
		return false
	}

	if p.justPressed && !d.armed && !d.active {
		if p.allowStart && p.queueLen > 1 && p.hoveredRow >= 0 {
			idx := p.scroll + p.hoveredRow
			if idx >= 0 && idx < p.queueLen {
				d.armed = true
				d.pressRow = idx
				d.pressY = p.cursorY
				d.queueLen = p.queueLen
				d.queueRev = p.queueRev
				d.target = -1
				d.scrollTick = 0
			}
		}
		return false
	}

	if !d.armed && !d.active {
		return false
	}
	if p.queueLen != d.queueLen || p.queueRev != d.queueRev {
		d.clear()
		return false
	}

	if !d.active {
		if absInt(p.cursorY-d.pressY) < listDragThresholdPx {
			return false
		}
		d.active = true
		if p.onActivate != nil {
			d.indices = append(d.indices[:0], p.onActivate(d.pressRow)...)
		} else {
			d.indices = append(d.indices[:0], d.pressRow)
		}
	}

	scroll := p.scroll
	if p.maxScroll > 0 {
		switch {
		case p.cursorY < p.listTop+p.rowHeight/2 && scroll > 0:
			cadence := listDragAutoScrollTicks
			if p.cursorY < p.listTop {
				cadence = listDragFastScrollTicks
			}
			d.scrollTick++
			if d.scrollTick >= cadence {
				d.scrollTick = 0
				if p.onScroll != nil {
					scroll = p.onScroll(-1)
				}
			}
		case p.cursorY > p.listBottom-p.rowHeight/2 && scroll < p.maxScroll:
			cadence := listDragAutoScrollTicks
			if p.cursorY > p.listBottom {
				cadence = listDragFastScrollTicks
			}
			d.scrollTick++
			if d.scrollTick >= cadence {
				d.scrollTick = 0
				if p.onScroll != nil {
					scroll = p.onScroll(1)
				}
			}
		default:
			d.scrollTick = 0
		}
	}

	d.target = listDropTarget(p.listTop, p.cursorY, p.rowHeight, p.visibleRows, scroll, p.queueLen)
	return false
}

func drawDropIndicator(screen *ebiten.Image, d *listDragState, listRect image.Rectangle, rowHeight, visibleRows, scroll, qLen int, col color.Color, padX float32) {
	if screen == nil || d == nil || !d.active {
		return
	}
	for _, idx := range d.indices {
		if idx < scroll || idx >= scroll+visibleRows {
			continue
		}
		rowY := listRect.Min.Y + (idx-scroll)*rowHeight
		vector.StrokeRect(
			screen,
			float32(listRect.Min.X)+padX+0.5,
			float32(rowY)+0.5,
			float32(listRect.Dx())-2*padX-1,
			float32(rowHeight-1),
			1,
			col,
			false,
		)
	}
	if _, changed := listDropResult(d.indices, d.target, qLen); !changed {
		return
	}
	slotRow := d.target - scroll
	if slotRow < 0 || slotRow > visibleRows {
		return
	}
	lineY := listRect.Min.Y + slotRow*rowHeight
	if lineY < listRect.Min.Y+1 {
		lineY = listRect.Min.Y + 1
	} else if lineY > listRect.Max.Y-2 {
		lineY = listRect.Max.Y - 2
	}
	x := float32(listRect.Min.X) + padX
	w := float32(listRect.Dx()) - 2*padX
	vector.DrawFilledRect(screen, x, float32(lineY-1), w, 2, col, false)
	vector.DrawFilledRect(screen, x, float32(lineY-2), 2, 4, col, false)
	vector.DrawFilledRect(screen, float32(listRect.Max.X)-padX-2, float32(lineY-2), 2, 4, col, false)
}

func stepSelection(selected, scroll, count, delta int) (int, int) {
	next := selected + delta
	if next < 0 {
		next = 0
	} else if next >= count {
		next = count - 1
	}
	if next < scroll {
		scroll = next
	} else if next >= scroll+VisibleResultRows {
		scroll = next - VisibleResultRows + 1
	}
	return next, scroll
}

func clampScroll(offset, count int) int {
	if count <= VisibleResultRows || offset < 0 {
		return 0
	}
	maxOffset := count - VisibleResultRows
	if offset > maxOffset {
		return maxOffset
	}
	return offset
}
