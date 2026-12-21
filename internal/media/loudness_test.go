package media

import (
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const testRate = 48000

// sine is a stereo 1 kHz sine at amp; at 1 kHz K-weighting cancels BS.1770's
// -0.691 offset, so a stereo sine at amp measures 20*log10(amp) LUFS.
func sine(amp float64, frames, start int) [][]float32 {
	l, r := make([]float32, frames), make([]float32, frames)
	for i := range frames {
		v := float32(amp * math.Sin(2*math.Pi*1000*float64(start+i)/testRate))
		l[i], r[i] = v, v
	}
	return [][]float32{l, r}
}

func interleave(chans [][]float32) []float32 {
	out := make([]float32, 0, len(chans)*len(chans[0]))
	for i := range chans[0] {
		for _, ch := range chans {
			out = append(out, ch[i])
		}
	}
	return out
}

func TestLoudnessKWeightCoefficients48k(t *testing.T) {
	t.Parallel()
	var f kWeightFilter
	f.init(48000)
	// ITU-R BS.1770-4 Table 1 (pre-filter) and Table 2 (RLB filter).
	want := []float64{1.53512485958697, -2.69169618940638, 1.19839281085285, -1.69065929318241, 0.73248077421585,
		1, -2, 1, -1.99004745483398, 0.99007225036621}
	got := []float64{f.shelf.b0, f.shelf.b1, f.shelf.b2, f.shelf.a1, f.shelf.a2,
		f.highpass.b0, f.highpass.b1, f.highpass.b2, f.highpass.a1, f.highpass.a2}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-8 {
			t.Errorf("coefficient %d = %.14f, want %.14f", i, got[i], want[i])
		}
	}
}

func TestMeasureLUFSInterleaved(t *testing.T) {
	t.Parallel()
	for _, dbfs := range []float64{0, -16} {
		got, peak, ok := MeasureLUFSInterleaved(interleave(sine(dbToLinear(dbfs), 3*testRate, 0)), testRate, 2)
		t.Logf("%g dBFS stereo 1 kHz sine: %.3f LUFS, peak %.4f", dbfs, got, peak)
		if !ok || math.Abs(got-dbfs) > 0.5 {
			t.Errorf("%g dBFS sine measured %.3f LUFS (ok=%v), want %g ± 0.5", dbfs, got, ok, dbfs)
		}
	}
	if _, _, ok := MeasureLUFSInterleaved(nil, testRate, 2); ok {
		t.Error("empty input measured")
	}
	if _, _, ok := MeasureLUFSInterleaved(interleave(sine(dbToLinear(-60), testRate, 0)), testRate, 2); ok {
		t.Error("audio below the silence gate measured")
	}
}

func TestStreamLoudnessMetadataGain(t *testing.T) {
	for _, tc := range []struct {
		meta LoudnessMeta
		want float64
	}{
		{NewLoudnessMeta(math.NaN(), 1), 1},
		{NewLoudnessMeta(-61, 1), 1},
		{NewLoudnessMeta(-14, math.NaN()), 1},
		{NewLoudnessMeta(-30, 0), dbToLinear(9)},
		{NewLoudnessMeta(-6, 0), dbToLinear(-8)},
		{NewLoudnessMeta(-30, 1), LoudnessLimiterCeiling},
		{NewLoudnessMeta(-30, 3), LoudnessLimiterCeiling / 2},
	} {
		if got := MetadataGainLinear(tc.meta, LoudnessTargetLUFS, LoudnessPCMMaxBoostDB, LoudnessPCMMaxCutDB); math.IsNaN(got) || math.Abs(got-tc.want) > 1e-8 {
			t.Errorf("gain(%v)=%g want %g", tc.meta, got, tc.want)
		}
	}
}

// Compare the input meter against ffmpeg for both loud and quiet programmes.
func TestLoudnessEBUR128Live(t *testing.T) {
	t.Parallel()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	dir := t.TempDir()
	for _, c := range []struct {
		name string
		dbfs float64
	}{{"loud", -6}, {"quiet", -24}} {
		// 20 s of 1 kHz with a slow ±3 dB swell, so the level keeps moving.
		frames := 20 * testRate
		in := [][]float32{make([]float32, frames), make([]float32, frames)}
		for i := range frames {
			ts := float64(i) / testRate
			v := float32(dbToLinear(c.dbfs+3*math.Sin(2*math.Pi*0.5*ts)) * math.Sin(2*math.Pi*1000*ts))
			in[0][i], in[1][i] = v, v
		}
		ownIn, _, ok := MeasureLUFSInterleaved(interleave(in), testRate, 2)
		if !ok || math.IsNaN(ownIn) {
			t.Fatal("failed to measure input programme")
		}
		inPath := filepath.Join(dir, c.name+"-in.wav")
		writeFloatWAV(t, inPath, interleave(in))

		inI, inTP := ebur128(t, ffmpeg, inPath)
		t.Logf("%s: input %.1f LUFS (ours %.2f) TP %.1f dBTP", c.name, inI, ownIn, inTP)
		if math.Abs(ownIn-inI) > 0.5 {
			t.Errorf("%s: MeasureLUFSInterleaved %.2f, ffmpeg %.1f", c.name, ownIn, inI)
		}

	}
}

var (
	ebuI  = regexp.MustCompile(`I:\s+(-?[\d.]+) LUFS`)
	ebuTP = regexp.MustCompile(`True peak:\s+Peak:\s+(-?[\d.]+|-inf) dBFS`)
)

func ebur128(t *testing.T, ffmpeg, path string) (integrated, truePeak float64) {
	t.Helper()
	out, err := exec.Command(ffmpeg, "-hide_banner", "-nostats", "-i", path, "-af", "ebur128=peak=true", "-f", "null", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	_, summary, ok := strings.Cut(string(out), "Summary:")
	i, tp := ebuI.FindStringSubmatch(summary), ebuTP.FindStringSubmatch(summary)
	if !ok || i == nil || tp == nil {
		t.Fatalf("no ebur128 summary in:\n%s", out)
	}
	integrated, _ = strconv.ParseFloat(i[1], 64)
	truePeak, _ = strconv.ParseFloat(tp[1], 64)
	return integrated, truePeak
}

// writeFloatWAV writes 48 kHz stereo float32 PCM as a WAVE_FORMAT_IEEE_FLOAT file.
func writeFloatWAV(t *testing.T, path string, pcm []float32) {
	t.Helper()
	const channels = 2
	data := uint32(len(pcm) * 4)
	b := make([]byte, 0, 44+data)
	b = append(b, "RIFF"...)
	b = binary.LittleEndian.AppendUint32(b, 36+data)
	b = append(b, "WAVEfmt "...)
	b = binary.LittleEndian.AppendUint32(b, 16)
	b = binary.LittleEndian.AppendUint16(b, 3) // IEEE float
	b = binary.LittleEndian.AppendUint16(b, channels)
	b = binary.LittleEndian.AppendUint32(b, testRate)
	b = binary.LittleEndian.AppendUint32(b, testRate*channels*4)
	b = binary.LittleEndian.AppendUint16(b, channels*4)
	b = binary.LittleEndian.AppendUint16(b, 32)
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, data)
	for _, v := range pcm {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
