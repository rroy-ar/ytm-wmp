package audio

import (
	"encoding/binary"
	"io"
	"math"
	"sync"
	"sync/atomic"
)

const (
	// VisRingCapacity is the number of mono samples retained for visualization (~85ms at 48 kHz).
	VisRingCapacity = 4096
	// VisFFTSize is the radix-2 FFT window length used by ComputeSpectrum.
	VisFFTSize = 1024
	// VisBarCount is the number of spectrum bars across the 76px Winamp visualizer.
	VisBarCount = 19
)

// VisRing is a thread-safe circular buffer of mono float32 PCM samples.
type VisRing struct {
	mu    sync.Mutex
	buf   []float32
	write int
	count int
	seq   atomic.Uint64
}

// NewVisRing creates a ring buffer with capacity samples (defaults to VisRingCapacity).
func NewVisRing(capacity int) *VisRing {
	if capacity <= 0 {
		capacity = VisRingCapacity
	}
	return &VisRing{buf: make([]float32, capacity)}
}

// Seq returns a monotonic sequence counter bumped on Push and Reset.
func (r *VisRing) Seq() uint64 {
	return r.seq.Load()
}

// Reset clears all buffered samples.
func (r *VisRing) Reset() {
	r.mu.Lock()
	clear(r.buf)
	r.write = 0
	r.count = 0
	r.seq.Add(1)
	r.mu.Unlock()
}

// Push appends mono samples into the ring buffer.
func (r *VisRing) Push(samples []float32) {
	if len(samples) == 0 {
		return
	}
	r.mu.Lock()
	capN := len(r.buf)
	if len(samples) >= capN {
		samples = samples[len(samples)-capN:]
		copy(r.buf, samples)
		r.write = 0
		r.count = capN
		r.seq.Add(1)
		r.mu.Unlock()
		return
	}
	first := capN - r.write
	if len(samples) <= first {
		copy(r.buf[r.write:], samples)
	} else {
		copy(r.buf[r.write:], samples[:first])
		copy(r.buf, samples[first:])
	}
	r.write += len(samples)
	if r.write >= capN {
		r.write -= capN
	}
	r.count += len(samples)
	if r.count > capN {
		r.count = capN
	}
	r.seq.Add(1)
	r.mu.Unlock()
}

// Latest copies up to len(dst) most-recent samples in chronological order (oldest first).
func (r *VisRing) Latest(dst []float32) int {
	n, _ := r.LatestWithSeq(dst)
	return n
}

// LatestWithSeq atomically copies the most-recent samples and returns the matching
// ring sequence counter observed under the same lock.
func (r *VisRing) LatestWithSeq(dst []float32) (int, uint64) {
	r.mu.Lock()
	seq := r.seq.Load()
	n := r.count
	if n > len(dst) {
		n = len(dst)
	}
	if n == 0 {
		r.mu.Unlock()
		return 0, seq
	}
	capN := len(r.buf)
	start := (r.write - n + capN) % capN
	first := capN - start
	if first >= n {
		copy(dst[:n], r.buf[start:start+n])
	} else {
		copy(dst[:first], r.buf[start:])
		copy(dst[first:n], r.buf[:n-first])
	}
	r.mu.Unlock()
	return n, seq
}

// VisTapReader tees f32le stereo PCM frames read from src into a VisRing.
type VisTapReader struct {
	src    io.Reader
	ring   *VisRing
	rem    [FrameSize]byte
	remLen int
	mono   []float32
}

// NewVisTapReader creates a tee reader that forwards all bytes from src while
// pushing mono-downmixed samples into ring.
func NewVisTapReader(src io.Reader, ring *VisRing) *VisTapReader {
	return &VisTapReader{
		src:  src,
		ring: ring,
		mono: make([]float32, 0, 1024),
	}
}

// Read reads from src and tees complete stereo frames into the ring buffer.
func (t *VisTapReader) Read(p []byte) (int, error) {
	n, err := t.src.Read(p)
	if n > 0 && t.ring != nil {
		t.pushBytes(p[:n])
	}
	return n, err
}

func (t *VisTapReader) pushBytes(data []byte) {
	t.mono = t.mono[:0]
	if t.remLen > 0 {
		need := FrameSize - t.remLen
		if len(data) < need {
			copy(t.rem[t.remLen:], data)
			t.remLen += len(data)
			return
		}
		copy(t.rem[t.remLen:], data[:need])
		t.mono = append(t.mono, frameToMono(t.rem[:FrameSize]))
		t.remLen = 0
		data = data[need:]
	}

	complete := (len(data) / FrameSize) * FrameSize
	for off := 0; off < complete; off += FrameSize {
		t.mono = append(t.mono, frameToMono(data[off:off+FrameSize]))
	}
	if tail := len(data) - complete; tail > 0 {
		copy(t.rem[:], data[complete:])
		t.remLen = tail
	}
	if len(t.mono) > 0 {
		t.ring.Push(t.mono)
	}
}

func frameToMono(frame []byte) float32 {
	l := math.Float32frombits(binary.LittleEndian.Uint32(frame[0:4]))
	r := math.Float32frombits(binary.LittleEndian.Uint32(frame[4:8]))
	s := (l + r) * 0.5
	if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
		return 0
	}
	return s
}

var (
	hannWindow1024   [VisFFTSize]float64
	fftBitRev1024    [VisFFTSize]int
	fftTwiddleRe1024 [VisFFTSize]float64
	fftTwiddleIm1024 [VisFFTSize]float64
	visBarBins19     [VisBarCount][2]int
)

func init() {
	for i := range hannWindow1024 {
		hannWindow1024[i] = 0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)/float64(VisFFTSize-1)))
	}
	j := 0
	for i := 1; i < VisFFTSize; i++ {
		bit := VisFFTSize >> 1
		for j&bit != 0 {
			j ^= bit
			bit >>= 1
		}
		j ^= bit
		fftBitRev1024[i] = j
	}
	for size := 2; size <= VisFFTSize; size <<= 1 {
		half := size >> 1
		angleStep := -2.0 * math.Pi / float64(size)
		for k := 0; k < half; k++ {
			angle := angleStep * float64(k)
			fftTwiddleRe1024[half+k] = math.Cos(angle)
			fftTwiddleIm1024[half+k] = math.Sin(angle)
		}
	}
	for b := 0; b < VisBarCount; b++ {
		visBarBins19[b][0], visBarBins19[b][1] = spectrumBarBinRange(b, VisBarCount)
	}
}

func spectrumBarBinRange(b, numBars int) (int, int) {
	const minFreq = 60.0
	const maxFreq = 16000.0
	binHz := float64(SampleRate) / float64(VisFFTSize)
	maxBin := VisFFTSize/2 - 1

	fLow := minFreq * math.Pow(maxFreq/minFreq, float64(b)/float64(numBars))
	fHigh := minFreq * math.Pow(maxFreq/minFreq, float64(b+1)/float64(numBars))
	k0 := int(math.Floor(fLow / binHz))
	k1 := int(math.Ceil(fHigh / binHz))
	if k0 < 1 {
		k0 = 1
	}
	if k1 <= k0 {
		k1 = k0 + 1
	}
	if k1 > maxBin {
		k1 = maxBin
	}
	if k0 > maxBin {
		k0 = maxBin
	}
	return k0, k1
}

// ComputeSpectrum runs a Hann-windowed 1024-point FFT on samples and writes
// normalized [0, 1] logarithmic band energies into bars.
func ComputeSpectrum(samples []float32, bars []float64) {
	if len(bars) == 0 {
		return
	}
	if len(samples) == 0 {
		clear(bars)
		return
	}

	var re, im [VisFFTSize]float64
	if len(samples) > VisFFTSize {
		samples = samples[len(samples)-VisFFTSize:]
	}
	offset := VisFFTSize - len(samples)
	for i, s := range samples {
		re[offset+i] = float64(s) * hannWindow1024[offset+i]
	}

	fftRadix2Real1024(&re, &im)

	numBars := len(bars)
	usePrecomputed := numBars == VisBarCount
	const normFactor = 1.0 / (float64(VisFFTSize) * 0.25)

	for b := 0; b < numBars; b++ {
		var k0, k1 int
		if usePrecomputed {
			k0, k1 = visBarBins19[b][0], visBarBins19[b][1]
		} else {
			k0, k1 = spectrumBarBinRange(b, numBars)
		}

		peakMag2 := 0.0
		for k := k0; k <= k1; k++ {
			rk, ik := re[k], im[k]
			mag2 := rk*rk + ik*ik
			if mag2 > peakMag2 {
				peakMag2 = mag2
			}
		}

		// Normalize by N/4 (Hann coherent gain ~0.5 * N/2) and map [-60 dB, 0 dB] -> [0, 1].
		norm := math.Sqrt(peakMag2) * normFactor
		if norm < 1e-6 {
			bars[b] = 0
			continue
		}
		db := 20.0 * math.Log10(norm)
		val := (db + 60.0) / 60.0
		if val < 0 {
			val = 0
		} else if val > 1 {
			val = 1
		}
		bars[b] = val
	}
}

func fftRadix2Real1024(re, im *[VisFFTSize]float64) {
	// im is zero-initialized on entry, so only re needs bit-reversal permutation.
	for i := 1; i < VisFFTSize; i++ {
		j := fftBitRev1024[i]
		if i < j {
			re[i], re[j] = re[j], re[i]
		}
	}
	for size := 2; size <= VisFFTSize; size <<= 1 {
		half := size >> 1
		for start := 0; start < VisFFTSize; start += size {
			for k := 0; k < half; k++ {
				wRe := fftTwiddleRe1024[half+k]
				wIm := fftTwiddleIm1024[half+k]
				even := start + k
				odd := even + half
				tRe := wRe*re[odd] - wIm*im[odd]
				tIm := wRe*im[odd] + wIm*re[odd]
				re[odd] = re[even] - tRe
				im[odd] = im[even] - tIm
				re[even] += tRe
				im[even] += tIm
			}
		}
	}
}
