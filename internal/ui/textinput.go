package ui

import (
	"image"
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/exp/textinput"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

// textField is a single-line UTF-8 rune buffer with caret navigation,
// horizontal windowing, and Ebitengine IME Composer support.
type textField struct {
	text  string
	caret int

	preedit string

	composer      *textinput.Composer
	sessionActive bool
	caretBounds   image.Rectangle
	changed       bool
	committedTick bool
	endedByUser   bool
	imeHandled    bool
	imeCommitted  bool
}

func (f *textField) Text() string {
	return f.text
}

func (f *textField) Caret() int {
	return f.caret
}

func (f *textField) Preedit() string {
	return f.preedit
}

func (f *textField) SetText(s string) {
	clean := sanitizeSingleLine(s)
	f.text = clean
	f.caret = utf8.RuneCountInString(clean)
	f.preedit = ""
}

func (f *textField) Clear() {
	f.SetText("")
}

func (f *textField) Insert(s string) bool {
	clean := sanitizeSingleLine(s)
	if clean == "" {
		return false
	}
	runes := []rune(f.text)
	caret := clampCaret(f.caret, len(runes))
	ins := []rune(clean)

	out := make([]rune, 0, len(runes)+len(ins))
	out = append(out, runes[:caret]...)
	out = append(out, ins...)
	out = append(out, runes[caret:]...)
	f.text = string(out)
	f.caret = caret + len(ins)
	return true
}

func (f *textField) Backspace() bool {
	if f.caret <= 0 {
		return false
	}
	runes := []rune(f.text)
	caret := clampCaret(f.caret, len(runes))
	if caret == 0 {
		return false
	}
	out := make([]rune, 0, len(runes)-1)
	out = append(out, runes[:caret-1]...)
	out = append(out, runes[caret:]...)
	f.text = string(out)
	f.caret = caret - 1
	return true
}

func (f *textField) Delete() bool {
	runes := []rune(f.text)
	caret := clampCaret(f.caret, len(runes))
	if caret >= len(runes) {
		return false
	}
	out := make([]rune, 0, len(runes)-1)
	out = append(out, runes[:caret]...)
	out = append(out, runes[caret+1:]...)
	f.text = string(out)
	return true
}

func (f *textField) MoveLeft() bool {
	if f.caret <= 0 {
		return false
	}
	f.caret--
	return true
}

func (f *textField) MoveRight() bool {
	n := utf8.RuneCountInString(f.text)
	if f.caret >= n {
		f.caret = n
		return false
	}
	f.caret++
	return true
}

func (f *textField) Home() bool {
	if f.caret == 0 {
		return false
	}
	f.caret = 0
	return true
}

func (f *textField) End() bool {
	n := utf8.RuneCountInString(f.text)
	if f.caret == n {
		return false
	}
	f.caret = n
	return true
}

// DisplayWindow returns a horizontally scrolled slice of text+preedit around the
// caret that fits within maxRunes, along with the caret column and preedit span
// relative to the returned slice.
func (f *textField) DisplayWindow(maxRunes int) (visible string, caretCol, preStartCol, preEndCol int) {
	if maxRunes <= 0 {
		return "", 0, -1, -1
	}
	base := []rune(f.text)
	caret := clampCaret(f.caret, len(base))
	pre := []rune(f.preedit)

	combined := make([]rune, 0, len(base)+len(pre))
	combined = append(combined, base[:caret]...)
	combined = append(combined, pre...)
	combined = append(combined, base[caret:]...)

	cursor := caret + len(pre)
	start := 0
	if len(combined) > maxRunes {
		if cursor > maxRunes-1 {
			start = cursor - (maxRunes - 1)
		}
		if start+maxRunes > len(combined) {
			start = len(combined) - maxRunes
		}
		if start < 0 {
			start = 0
		}
	}
	end := start + maxRunes
	if end > len(combined) {
		end = len(combined)
	}

	visible = string(combined[start:end])
	caretCol = cursor - start
	if caretCol < 0 {
		caretCol = 0
	} else if caretCol > end-start {
		caretCol = end - start
	}

	if len(pre) == 0 {
		return visible, caretCol, -1, -1
	}
	pStart := caret - start
	pEnd := caret + len(pre) - start
	if pEnd <= 0 || pStart >= end-start {
		return visible, caretCol, -1, -1
	}
	if pStart < 0 {
		pStart = 0
	}
	if pEnd > end-start {
		pEnd = end - start
	}
	return visible, caretCol, pStart, pEnd
}

// UpdateIME pumps the Ebitengine IME Composer when focused. It returns whether
// the IME consumed keyboard input this tick, whether a commit occurred (so
// AppendInputChars should be skipped), whether text changed, and whether the
// platform ended text input.
func (f *textField) UpdateIME(focused bool, caretBounds image.Rectangle) (handled, committed, changed, ended bool) {
	f.caretBounds = caretBounds
	if !focused {
		if f.composer != nil && f.sessionActive {
			f.composer.Cancel()
			f.sessionActive = false
		}
		f.preedit = ""
		return false, false, false, false
	}
	f.ensureComposer()
	f.changed = false
	f.committedTick = false
	f.endedByUser = false

	h, err := f.composer.Update()
	if err != nil {
		return h, f.committedTick, f.changed, f.endedByUser
	}
	return h, f.committedTick, f.changed, f.endedByUser
}

func (f *textField) UpdateIMEFor(enabled, focused bool, caretBounds image.Rectangle) (changed, ended bool) {
	if !enabled {
		f.imeHandled = false
		f.imeCommitted = false
		return false, false
	}
	var handled, committed bool
	handled, committed, changed, ended = f.UpdateIME(focused, caretBounds)
	f.imeHandled = handled
	f.imeCommitted = committed
	return changed, ended
}

type textKeyCallbacks struct {
	AllowUpDown bool
	OnSubmit    func()
	OnCancel    func()
	OnPaste     func()
	OnClear     func()
	OnChange    func()
	OnStep      func(delta int)
}

func (f *textField) HandleKeys(cb textKeyCallbacks) {
	if inpututil.IsKeyJustPressed(ebiten.KeyEscape) {
		if cb.OnCancel != nil {
			cb.OnCancel()
		}
		return
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyEnter) || inpututil.IsKeyJustPressed(ebiten.KeyKPEnter) {
		if cb.OnSubmit != nil {
			cb.OnSubmit()
		}
		return
	}
	if isPasteJustPressed() {
		if cb.OnPaste != nil {
			cb.OnPaste()
		}
		return
	}
	if isClearLineJustPressed() {
		if cb.OnClear != nil {
			cb.OnClear()
		} else {
			f.Clear()
			if cb.OnChange != nil {
				cb.OnChange()
			}
		}
		return
	}
	if f.imeHandled {
		return
	}
	if keyRepeatActive(ebiten.KeyLeft) {
		f.MoveLeft()
	}
	if keyRepeatActive(ebiten.KeyRight) {
		f.MoveRight()
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyHome) {
		f.Home()
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyEnd) {
		f.End()
	}
	if cb.AllowUpDown && cb.OnStep != nil {
		if inpututil.IsKeyJustPressed(ebiten.KeyUp) {
			cb.OnStep(-1)
		}
		if inpututil.IsKeyJustPressed(ebiten.KeyDown) {
			cb.OnStep(1)
		}
	}
	changed := false
	ctrlWithoutAlt := ebiten.IsKeyPressed(ebiten.KeyControl) && !ebiten.IsKeyPressed(ebiten.KeyAlt)
	if !ctrlWithoutAlt && !ebiten.IsKeyPressed(ebiten.KeyMeta) && !f.imeCommitted {
		if chars := ebiten.AppendInputChars(nil); len(chars) > 0 {
			if f.Insert(string(chars)) {
				changed = true
			}
		}
	}
	if keyRepeatActive(ebiten.KeyBackspace) && f.Backspace() {
		changed = true
	}
	if keyRepeatActive(ebiten.KeyDelete) && f.Delete() {
		changed = true
	}
	if changed && cb.OnChange != nil {
		cb.OnChange()
	}
}

func (f *textField) Draw(screen *ebiten.Image, rect image.Rectangle, focused bool, placeholder string, maxRunes int, blinkOn bool) {
	border := colBorder
	if focused {
		border = colFocusBorder
	}
	vector.DrawFilledRect(screen, float32(rect.Min.X), float32(rect.Min.Y), float32(rect.Dx()), float32(rect.Dy()), colSurfaceBg, false)
	vector.StrokeRect(screen, float32(rect.Min.X)+0.5, float32(rect.Min.Y)+0.5, float32(rect.Dx()-1), float32(rect.Dy()-1), 1, border, false)

	if f.text == "" && f.preedit == "" && !focused {
		if placeholder != "" {
			ebitenutil.DebugPrintAt(screen, placeholder, rect.Min.X+3, rect.Min.Y)
		}
		return
	}
	vis, caretCol, preStart, preEnd := f.DisplayWindow(maxRunes)
	textX := rect.Min.X + 3
	ebitenutil.DebugPrintAt(screen, vis, textX, rect.Min.Y)
	if preStart >= 0 && preEnd > preStart {
		px := float32(textX + preStart*6)
		pw := float32((preEnd - preStart) * 6)
		vector.DrawFilledRect(screen, px, float32(rect.Max.Y-3), pw, 1, colPreeditAccent, false)
	}
	if focused && blinkOn {
		cx := float32(textX + caretCol*6)
		if cx > float32(rect.Max.X-3) {
			cx = float32(rect.Max.X - 3)
		}
		vector.DrawFilledRect(screen, cx, float32(rect.Min.Y+2), 1, float32(rect.Dy()-4), colFocusBorder, false)
	}
}

func (f *textField) ConfirmIME() {
	if f.composer != nil && f.sessionActive {
		f.composer.Confirm()
		f.sessionActive = false
	}
}

func (f *textField) ensureComposer() {
	if f.composer != nil {
		return
	}
	f.composer = &textinput.Composer{
		OnNewSession: func() *textinput.SessionOptions {
			f.sessionActive = true
			runes := []rune(f.text)
			caret := clampCaret(f.caret, len(runes))
			return &textinput.SessionOptions{
				CaretBounds:     f.caretBounds,
				TextBeforeCaret: string(runes[:caret]),
				TextAfterCaret:  string(runes[caret:]),
			}
		},
		OnComposition: func(c *textinput.Composition) {
			if c == nil {
				f.preedit = ""
				return
			}
			f.preedit = sanitizeSingleLine(c.Text())
		},
		OnCommit: func(c *textinput.Commit) {
			f.preedit = ""
			if c == nil {
				return
			}
			repBefore, repAfter := c.IsSurroundingTextReplaced()
			if repBefore || repAfter {
				before, after := c.SurroundingText()
				cleanBefore := sanitizeSingleLine(before)
				cleanText := sanitizeSingleLine(c.Text())
				cleanAfter := sanitizeSingleLine(after)
				f.text = cleanBefore + cleanText + cleanAfter
				f.caret = utf8.RuneCountInString(cleanBefore) + utf8.RuneCountInString(cleanText)
				f.changed = true
				f.committedTick = true
				return
			}
			if f.Insert(c.Text()) {
				f.changed = true
				f.committedTick = true
			}
		},
		OnEndByUser: func() {
			f.sessionActive = false
			f.preedit = ""
			f.endedByUser = true
		},
	}
}

func clampCaret(caret, n int) int {
	if caret < 0 {
		return 0
	}
	if caret > n {
		return n
	}
	return caret
}

func sanitizeSingleLine(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 0x20 && r != 0x7f {
			b.WriteRune(r)
		}
	}
	return b.String()
}
