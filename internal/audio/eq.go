package audio

import (
	"encoding/binary"
	"io"
	"math"
	"sync"
	"sync/atomic"
)

// NumEQBands is the number of bands in the classic 10-band graphic equalizer.
const NumEQBands = 10

// EQMaxGainDB is the maximum boost/cut in decibels for preamp and each band.
const EQMaxGainDB = 12.0

const maxZeroReads = 16

// EQFrequencies lists the classic Winamp 10-band equalizer center frequencies (Hz).
var EQFrequencies = [NumEQBands]float64{
	60, 170, 310, 600, 1000, 3000, 6000, 12000, 14000, 16000,
}

const eqFilterQ = 1.4142135623730951 // sqrt(2), ~1 octave bandwidth

// EQSettings configures the 10-band equalizer and preamp.
type EQSettings struct {
	Enabled  bool
	PreampDB float64
	BandsDB  [NumEQBands]float64
}

// ClampEQSettings clamps preamp and all band gains to [-EQMaxGainDB, +EQMaxGainDB].
func ClampEQSettings(s EQSettings) EQSettings {
	s.PreampDB = clampDB(s.PreampDB)
	for i := range s.BandsDB {
		s.BandsDB[i] = clampDB(s.BandsDB[i])
	}
	return s
}

// EQSliderToDB converts a [0, 100] UI slider value (50 = 0 dB) into [-12, +12] dB.
func EQSliderToDB(val float64) float64 {
	if math.IsNaN(val) || val <= 0 {
		return -EQMaxGainDB
	}
	if val >= 100 {
		return EQMaxGainDB
	}
	return (val - 50.0) / 50.0 * EQMaxGainDB
}

func clampDB(db float64) float64 {
	if math.IsNaN(db) {
		return 0
	}
	if db < -EQMaxGainDB {
		return -EQMaxGainDB
	}
	if db > EQMaxGainDB {
		return EQMaxGainDB
	}
	return db
}

type biquadCoeffs struct {
	b0, b1, b2 float64
	a1, a2     float64
}

type biquadState struct {
	z1L, z2L float64
	z1R, z2R float64
}

func peakingBiquad(freq, sampleRate, q, gainDB float64) (biquadCoeffs, bool) {
	if math.Abs(gainDB) < 1e-4 {
		return biquadCoeffs{b0: 1}, false
	}
	a := math.Pow(10, gainDB/40.0)
	w0 := 2.0 * math.Pi * freq / sampleRate
	cosW0 := math.Cos(w0)
	alpha := math.Sin(w0) / (2.0 * q)

	b0 := 1.0 + alpha*a
	b1 := -2.0 * cosW0
	b2 := 1.0 - alpha*a
	a0 := 1.0 + alpha/a
	a1 := -2.0 * cosW0
	a2 := 1.0 - alpha/a

	return biquadCoeffs{
		b0: b0 / a0,
		b1: b1 / a0,
		b2: b2 / a0,
		a1: a1 / a0,
		a2: a2 / a0,
	}, true
}

type eqSnapshot struct {
	settings     EQSettings
	preamp       float64
	unityPreamp  bool
	balance      float64
	leftGain     float64
	rightGain    float64
	unityBalance bool
	activeCoeffs [NumEQBands]biquadCoeffs
	numActive    int
	resetGen     uint64
}

// EQReader wraps an f32le stereo PCM io.Reader with a 10-band biquad EQ,
// preamp, and stereo balance.
type EQReader struct {
	src        io.Reader
	sampleRate float64

	setMu       sync.Mutex
	curSettings EQSettings
	curBalance  float64
	resetGen    uint64
	snap        atomic.Pointer[eqSnapshot]

	// Owned exclusively by the Read goroutine (zero lock contention on Read).
	states       [NumEQBands]biquadState
	lastResetGen uint64
	inBuf        [FrameSize]byte
	inLen        int
	outBuf       [FrameSize]byte
	outLen       int
	pendingErr   error
}

// NewEQReader creates an EQReader over src at SampleRate (48 kHz) with the given settings.
func NewEQReader(src io.Reader, settings EQSettings) *EQReader {
	r := &EQReader{
		src:        src,
		sampleRate: SampleRate,
	}
	r.SetEQ(settings)
	return r
}

// SetEQ updates the equalizer settings live. Safe for concurrent use with Read.
func (r *EQReader) SetEQ(s EQSettings) {
	s = ClampEQSettings(s)
	r.setMu.Lock()
	if !r.curSettings.Enabled && s.Enabled {
		r.resetGen++
	}
	r.curSettings = s
	r.publishSnapshotLocked()
	r.setMu.Unlock()
}

// SetBalance updates stereo balance in [-1, 1] (0 = center). Safe for concurrent use with Read.
func (r *EQReader) SetBalance(balance float64) {
	balance = ClampBalance(balance)
	r.setMu.Lock()
	r.curBalance = balance
	r.publishSnapshotLocked()
	r.setMu.Unlock()
}

func (r *EQReader) publishSnapshotLocked() {
	s := r.curSettings
	bal := r.curBalance
	preamp := math.Pow(10, s.PreampDB/20.0)
	leftGain, rightGain := 1.0, 1.0
	if bal < 0 {
		rightGain = 1.0 + bal
	} else if bal > 0 {
		leftGain = 1.0 - bal
	}
	next := &eqSnapshot{
		settings:     s,
		preamp:       preamp,
		unityPreamp:  math.Abs(preamp-1.0) < 1e-6,
		balance:      bal,
		leftGain:     leftGain,
		rightGain:    rightGain,
		unityBalance: math.Abs(bal) < 1e-6,
		resetGen:     r.resetGen,
	}
	numActive := 0
	for i, freq := range EQFrequencies {
		c, active := peakingBiquad(freq, r.sampleRate, eqFilterQ, s.BandsDB[i])
		if active {
			next.activeCoeffs[numActive] = c
			numActive++
		}
	}
	next.numActive = numActive
	r.snap.Store(next)
}

// Settings returns a snapshot of the current EQ settings.
func (r *EQReader) Settings() EQSettings {
	return r.snap.Load().settings
}

// Balance returns the current stereo balance in [-1, 1].
func (r *EQReader) Balance() float64 {
	return r.snap.Load().balance
}

// Read reads PCM bytes from the underlying reader and applies EQ and balance.
func (r *EQReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	for {
		if r.outLen > 0 {
			n := copy(p, r.outBuf[:r.outLen])
			copy(r.outBuf[:], r.outBuf[n:r.outLen])
			r.outLen -= n
			if r.outLen == 0 && r.pendingErr != nil {
				err := r.pendingErr
				r.pendingErr = nil
				return n, err
			}
			return n, nil
		}

		if r.pendingErr != nil {
			err := r.pendingErr
			r.pendingErr = nil
			return 0, err
		}

		snap := r.snap.Load()
		if snap.resetGen != r.lastResetGen {
			r.states = [NumEQBands]biquadState{}
			r.lastResetGen = snap.resetGen
		}

		eqBypass := !snap.settings.Enabled || (snap.numActive == 0 && snap.unityPreamp)
		if eqBypass && snap.unityBalance && r.inLen == 0 {
			return r.src.Read(p)
		}

		if len(p) < FrameSize || r.inLen > 0 {
			var readErr error
			zeroReads := 0
			for r.inLen < FrameSize {
				n, err := r.src.Read(r.inBuf[r.inLen:])
				r.inLen += n
				if err != nil {
					readErr = err
					break
				}
				if n == 0 {
					zeroReads++
					if zeroReads >= maxZeroReads {
						readErr = io.ErrNoProgress
						break
					}
					continue
				}
				zeroReads = 0
			}
			if r.inLen == FrameSize {
				r.processFramesWith(r.inBuf[:FrameSize], snap)
				r.outBuf = r.inBuf
				r.outLen = FrameSize
				r.inLen = 0
			} else if r.inLen > 0 {
				copy(r.outBuf[:], r.inBuf[:r.inLen])
				r.outLen = r.inLen
				r.inLen = 0
			} else {
				return 0, readErr
			}
			n := copy(p, r.outBuf[:r.outLen])
			copy(r.outBuf[:], r.outBuf[n:r.outLen])
			r.outLen -= n
			if r.outLen == 0 {
				return n, readErr
			}
			r.pendingErr = readErr
			return n, nil
		}

		aligned := (len(p) / FrameSize) * FrameSize
		n, err := r.src.Read(p[:aligned])
		if n <= 0 {
			return n, err
		}

		complete := (n / FrameSize) * FrameSize
		if complete > 0 {
			r.processFramesWith(p[:complete], snap)
		}

		if tail := n - complete; tail > 0 {
			if err != nil {
				return n, err
			}
			copy(r.inBuf[:tail], p[complete:n])
			r.inLen = tail
			if complete == 0 {
				continue
			}
			return complete, nil
		}

		return complete, err
	}
}

func (r *EQReader) processFrames(buf []byte) {
	r.processFramesWith(buf, r.snap.Load())
}

func (r *EQReader) processFramesWith(buf []byte, snap *eqSnapshot) {
	if snap == nil {
		return
	}
	if snap.resetGen != r.lastResetGen {
		r.states = [NumEQBands]biquadState{}
		r.lastResetGen = snap.resetGen
	}

	applyEQ := snap.settings.Enabled && (snap.numActive > 0 || !snap.unityPreamp)
	if !applyEQ && snap.unityBalance {
		return
	}

	preamp := snap.preamp
	unityPreamp := snap.unityPreamp
	numActive := snap.numActive
	activeCoeffs := snap.activeCoeffs
	leftGain := snap.leftGain
	rightGain := snap.rightGain
	unityBalance := snap.unityBalance

	for off := 0; off+FrameSize <= len(buf); off += FrameSize {
		l := float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[off : off+4])))
		rv := float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[off+4 : off+8])))

		if applyEQ {
			if !unityPreamp {
				l *= preamp
				rv *= preamp
			}

			for j := 0; j < numActive; j++ {
				c := activeCoeffs[j]
				st := &r.states[j]

				yL := c.b0*l + st.z1L
				st.z1L = c.b1*l - c.a1*yL + st.z2L
				st.z2L = c.b2*l - c.a2*yL
				l = yL

				yR := c.b0*rv + st.z1R
				st.z1R = c.b1*rv - c.a1*yR + st.z2R
				st.z2R = c.b2*rv - c.a2*yR
				rv = yR
			}
		}

		if !unityBalance {
			l *= leftGain
			rv *= rightGain
		}

		binary.LittleEndian.PutUint32(buf[off:off+4], math.Float32bits(clampSample(l)))
		binary.LittleEndian.PutUint32(buf[off+4:off+8], math.Float32bits(clampSample(rv)))
	}
}

func clampSample(v float64) float32 {
	if v >= -1.0 && v <= 1.0 {
		return float32(v)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v > 1.0 {
		return 1.0
	}
	return -1.0
}
