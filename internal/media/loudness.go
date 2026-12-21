package media

import "math"

const (
	LoudnessTargetLUFS      = -14.0
	LoudnessPCMMaxBoostDB   = 9.0
	LoudnessPCMMaxCutDB     = 18.0
	LoudnessLimiterCeiling  = 0.89125 // -1.0 dBFS
	LoudnessSilenceGateDBFS = -50.0
	loudnessMaxChannels     = 8
)

// LoudnessMeta is what is known of a stream's loudness before it plays: from
// the service's metadata or from measuring its first decoded audio.
type LoudnessMeta struct {
	Valid bool
	LUFS  float64 // integrated loudness, e.g. -14.0, -7.5
	Peak  float64 // linear sample or true peak in (0, 2]; 0 means unknown
}

// NewLoudnessMeta validates measured values: a loudness outside [-60, 0] LUFS
// is not trusted, and a peak that is not positive is unknown.
func NewLoudnessMeta(lufs, peak float64) LoudnessMeta {
	if math.IsNaN(lufs) || lufs < -60 || lufs > 0 {
		return LoudnessMeta{}
	}
	if math.IsNaN(peak) || peak <= 0 {
		peak = 0
	}
	return LoudnessMeta{Valid: true, LUFS: lufs, Peak: min(peak, 2.0)}
}

// MetadataGainLinear is the gain that brings meta to targetLUFS, held within
// [-maxCutDB, +maxBoostDB] and, when the peak is known, low enough that the
// peak stays under the limiter's knee.
func MetadataGainLinear(meta LoudnessMeta, targetLUFS, maxBoostDB, maxCutDB float64) float64 {
	if !meta.Valid {
		return 1
	}
	g := dbToLinear(clamp(targetLUFS-meta.LUFS, -maxCutDB, maxBoostDB))
	if meta.Peak > 0 && g*meta.Peak > LoudnessLimiterCeiling {
		g = LoudnessLimiterCeiling / meta.Peak
	}
	return g
}

// MeasureLUFSInterleaved measures the integrated loudness (BS.1770-4, with its
// absolute and relative gates) and the sample peak of interleaved PCM. ok is
// false for no audio, an unsupported layout, or audio below the silence gate.
func MeasureLUFSInterleaved(pcm []float32, sampleRate float64, channels int) (lufs float64, peak float64, ok bool) {
	if sampleRate <= 0 || channels < 1 || channels > loudnessMaxChannels {
		return 0, 0, false
	}
	frames := len(pcm) / channels
	if frames == 0 {
		return 0, 0, false
	}
	var f kWeightFilter
	f.init(sampleRate)

	// Energy per 100 ms step; a gating block is four steps (400 ms, 75% overlap).
	step := max(1, int(math.Round(sampleRate/10)))
	steps := make([]float64, 0, frames/step+1)
	var sum float64
	n := 0
	for i := range frames {
		for c := range channels {
			v := pcm[i*channels+c]
			peak = max(peak, math.Abs(float64(v)))
			y := f.process(c, float64(v))
			sum += y * y
		}
		if n++; n == step {
			steps = append(steps, sum)
			sum, n = 0, 0
		}
	}
	var blocks []float64 // mean square per block, summed over channels
	if len(steps) < 4 {
		// Shorter than one gating block: measure all of it as one.
		for _, s := range steps {
			sum += s
		}
		blocks = append(blocks, sum/float64(frames))
	} else {
		for i := 0; i+4 <= len(steps); i++ {
			blocks = append(blocks, (steps[i]+steps[i+1]+steps[i+2]+steps[i+3])/float64(4*step))
		}
	}
	gated := func(threshold float64) float64 {
		var s float64
		var k int
		for _, b := range blocks {
			if b > 0 && msToLUFS(b) > threshold {
				s += b
				k++
			}
		}
		if k == 0 {
			return math.Inf(-1)
		}
		return msToLUFS(s / float64(k))
	}
	lufs = gated(-70)
	if !math.IsInf(lufs, -1) {
		lufs = gated(lufs - 10)
	}
	if lufs < LoudnessSilenceGateDBFS {
		return 0, peak, false
	}
	return lufs, peak, true
}

// kWeightFilter is the BS.1770-4 K-weighting: a high shelf for the head's
// acoustic effect, then the RLB high-pass, with state for each channel.
type kWeightFilter struct {
	shelf, highpass biquad
	state           [loudnessMaxChannels][2]biquadState
}

type biquad struct{ b0, b1, b2, a1, a2 float64 }

type biquadState struct{ s1, s2 float64 } // transposed direct form II

// init designs both stages for sampleRate with the bilinear transform; at
// 48 kHz they match the coefficients in BS.1770-4 Tables 1 and 2.
func (f *kWeightFilter) init(sampleRate float64) {
	const (
		shelfF0   = 1681.974450955533
		shelfGain = 3.999843853973347 // dB
		shelfQ    = 0.7071752369554196
		hpF0      = 38.13547087602444
		hpQ       = 0.5003270373238773
	)
	k := math.Tan(math.Pi * shelfF0 / sampleRate)
	vh := math.Pow(10, shelfGain/20)
	vb := math.Pow(vh, 0.4996667741545416)
	a0 := 1 + k/shelfQ + k*k
	f.shelf = biquad{
		b0: (vh + vb*k/shelfQ + k*k) / a0,
		b1: 2 * (k*k - vh) / a0,
		b2: (vh - vb*k/shelfQ + k*k) / a0,
		a1: 2 * (k*k - 1) / a0,
		a2: (1 - k/shelfQ + k*k) / a0,
	}
	k = math.Tan(math.Pi * hpF0 / sampleRate)
	a0 = 1 + k/hpQ + k*k
	f.highpass = biquad{
		b0: 1, b1: -2, b2: 1,
		a1: 2 * (k*k - 1) / a0,
		a2: (1 - k/hpQ + k*k) / a0,
	}
	f.state = [loudnessMaxChannels][2]biquadState{}
}

func (f *kWeightFilter) process(ch int, x float64) float64 {
	st := &f.state[ch]
	return f.highpass.process(&st[1], f.shelf.process(&st[0], x))
}

func (q *biquad) process(s *biquadState, x float64) float64 {
	y := q.b0*x + s.s1
	s.s1 = q.b1*x - q.a1*y + s.s2
	s.s2 = q.b2*x - q.a2*y
	return y
}

func msToLUFS(ms float64) float64 { return -0.691 + 10*math.Log10(ms) }

func dbToLinear(db float64) float64 { return math.Pow(10, db/20) }

func clamp(v, lo, hi float64) float64 { return min(max(v, lo), hi) }
