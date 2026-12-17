package skin

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func riffChunk(id string, body []byte) []byte {
	out := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(body)))
	out = append(out, body...)
	if len(body)%2 != 0 {
		out = append(out, 0)
	}
	return out
}

func uint32s(values ...uint32) []byte {
	var out []byte
	for _, v := range values {
		out = binary.LittleEndian.AppendUint32(out, v)
	}
	return out
}

// encodeAni builds an animated cursor; nil rates or seq leave their chunk out.
// Like some skins, it puts the sequence last and leaves the RIFF size at zero.
func encodeAni(rate uint32, rates, seq []uint32, frames ...[]byte) []byte {
	steps := len(frames)
	if seq != nil {
		steps = len(seq)
	}
	out := []byte("RIFF\x00\x00\x00\x00ACON")
	out = append(out, riffChunk("LIST", append([]byte("INFO"), riffChunk("IART", []byte("odd"))...))...)
	out = append(out, riffChunk("anih", uint32s(36, uint32(len(frames)), uint32(steps), 0, 0, 0, 0, rate, 1))...)
	if rates != nil {
		out = append(out, riffChunk("rate", uint32s(rates...))...)
	}
	list := []byte("fram")
	for _, f := range frames {
		list = append(list, riffChunk("icon", f)...)
	}
	out = append(out, riffChunk("LIST", list)...)
	if seq != nil {
		out = append(out, riffChunk("seq ", uint32s(seq...))...)
	}
	return out
}

func TestDecodeAnimation(t *testing.T) {
	frame := func(hot int) []byte { return encodeCur(curImage{w: 32, h: 32, bpp: 1, hotX: hot}) }
	type step struct{ hot, jiffies int }
	tests := []struct {
		name string
		data []byte
		want []step
	}{
		{"one rate for all", encodeAni(10, nil, nil, frame(0), frame(1)), []step{{0, 10}, {1, 10}}},
		{"rate per step", encodeAni(10, []uint32{3, 60}, nil, frame(0), frame(1)), []step{{0, 3}, {1, 60}}},
		{"missing rates use the default", encodeAni(10, []uint32{3}, nil, frame(0), frame(1)), []step{{0, 3}, {1, 10}}},
		{"sequence", encodeAni(5, nil, []uint32{1, 0, 1}, frame(0), frame(1)), []step{{1, 5}, {0, 5}, {1, 5}}},
		{"no delay", encodeAni(0, nil, nil, frame(0), frame(1)), []step{{0, 1}, {1, 1}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := decodeCursor(tc.data)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.Frames) != len(tc.want) {
				t.Fatalf("got %d steps, want %d", len(c.Frames), len(tc.want))
			}
			for i, want := range tc.want {
				f := c.Frames[i]
				if f.Hotspot.X != want.hot || f.Delay != time.Duration(want.jiffies)*cursorJiffy {
					t.Errorf("step %d = frame %d for %v, want %+v", i, f.Hotspot.X, f.Delay, want)
				}
			}
		})
	}

	c, err := decodeCursor(encodeAni(5, nil, []uint32{1, 0, 1}, frame(0), frame(1)))
	if err != nil {
		t.Fatal(err)
	}
	if c.Frames[0].Image != c.Frames[2].Image {
		t.Error("repeated frames should share their image")
	}
}

func TestDecodeAnimationRejectsBadFiles(t *testing.T) {
	still := encodeCur(curImage{w: 8, h: 8, bpp: 8})
	good := encodeAni(5, nil, nil, still, still)
	raw := bytes.Clone(good)
	raw[bytes.Index(raw, []byte("anih"))+8+32] = 0
	big := encodeCur(curImage{w: maxCursorSide, h: maxCursorSide, bpp: 1})
	var many [][]byte
	for range maxCursorAnimPixels/(maxCursorSide*maxCursorSide) + 1 {
		many = append(many, big)
	}
	tests := map[string][]byte{
		"not a cursor":     []byte("RIFF\x00\x00\x00\x00WAVE"),
		"only a signature": []byte("RIFF"),
		"no header":        []byte("RIFF\x00\x00\x00\x00ACON"),
		"no frames":        encodeAni(5, nil, nil),
		"raw frames":       raw,
		"truncated":        good[:len(good)-10],
		"damaged frame":    encodeAni(5, nil, nil, still, []byte("garbage!")),
		"nested animation": encodeAni(5, nil, nil, good),
		"missing frame":    encodeAni(5, nil, []uint32{0, 2}, still, still),
		"empty sequence":   encodeAni(5, nil, []uint32{}, still),
		"endless sequence": encodeAni(5, nil, make([]uint32, maxCursorSteps+1), still),
		"too many pixels":  encodeAni(5, nil, nil, many...),
	}
	for name, data := range tests {
		if c, err := decodeCursor(data); err == nil {
			t.Errorf("%s: decoded %d steps, want an error", name, len(c.Frames))
		}
	}
}
