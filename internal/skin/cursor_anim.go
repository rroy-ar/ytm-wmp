package skin

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

const (
	// maxCursorSteps caps the steps of one animation loop.
	maxCursorSteps = 256
	// maxCursorAnimPixels caps the decoded images of one animation, which is
	// 512 at the classic size.
	maxCursorAnimPixels = 512 << 10
	// cursorJiffy is the time unit of animated cursors.
	cursorJiffy = time.Second / 60
)

// aniChunks holds the parts of an ANI file that matter for playback.
type aniChunks struct {
	header, rate, seq []byte
	frames            [][]byte
}

// decodeAnimation reads a Windows animated cursor. Classic skins ship them under
// the usual .cur names.
func decodeAnimation(data []byte) (*Cursor, error) {
	const riffHeader = 12
	if len(data) < riffHeader || string(data[8:riffHeader]) != "ACON" {
		return nil, errors.New("not an animated cursor")
	}
	var chunks aniChunks
	// The size in the RIFF header is zero in some skins, so go by the file's.
	if err := chunks.read(data[riffHeader:], false); err != nil {
		return nil, err
	}

	const headerSize, flagIcon = 36, 1
	le := binary.LittleEndian
	if len(chunks.header) < headerSize {
		return nil, errors.New("animation has no header")
	}
	if le.Uint32(chunks.header[32:])&flagIcon == 0 {
		return nil, errors.New("raw animation frames are not supported")
	}
	if len(chunks.frames) == 0 {
		return nil, errors.New("animation has no frames")
	}

	images := make([]CursorFrame, len(chunks.frames))
	pixels := 0
	for i, frame := range chunks.frames {
		c, err := decodeStill(frame)
		if err != nil {
			return nil, fmt.Errorf("frame %d: %w", i, err)
		}
		images[i] = c.Frames[0]
		pixels += len(images[i].Image.Pix) / 4
		if pixels > maxCursorAnimPixels {
			return nil, fmt.Errorf("animation exceeds the %d-pixel limit", maxCursorAnimPixels)
		}
	}

	steps := len(images)
	if chunks.seq != nil {
		steps = len(chunks.seq) / 4
	}
	if steps == 0 || steps > maxCursorSteps {
		return nil, fmt.Errorf("animation has %d steps, limit is %d", steps, maxCursorSteps)
	}
	c := &Cursor{Frames: make([]CursorFrame, steps)}
	for i := range c.Frames {
		index := uint32(i)
		if chunks.seq != nil {
			index = le.Uint32(chunks.seq[i*4:])
		}
		if uint64(index) >= uint64(len(images)) {
			return nil, fmt.Errorf("step %d shows missing frame %d", i, index)
		}
		jiffies := le.Uint32(chunks.header[28:])
		if len(chunks.rate) >= (i+1)*4 {
			jiffies = le.Uint32(chunks.rate[i*4:])
		}
		c.Frames[i] = images[index]
		c.Frames[i].Delay = time.Duration(max(jiffies, 1)) * cursorJiffy
	}
	return c, nil
}

// read collects the chunks of a RIFF body. Frames sit one LIST deeper.
func (a *aniChunks) read(body []byte, nested bool) error {
	const chunkHeader = 8
	for len(body) >= chunkHeader {
		id := string(body[:4])
		size := uint64(binary.LittleEndian.Uint32(body[4:]))
		body = body[chunkHeader:]
		if size > uint64(len(body)) {
			return errors.New("truncated animation")
		}
		chunk := body[:size]
		switch id {
		case "anih":
			a.header = chunk
		case "rate":
			a.rate = chunk
		case "seq ":
			a.seq = chunk
		case "icon":
			a.frames = append(a.frames, chunk)
		case "LIST":
			if !nested && len(chunk) >= 4 && string(chunk[:4]) == "fram" {
				if err := a.read(chunk[4:], true); err != nil {
					return err
				}
			}
		}
		// Chunks are padded to an even size, except perhaps the last.
		body = body[min(size+size%2, uint64(len(body))):]
	}
	return nil
}
