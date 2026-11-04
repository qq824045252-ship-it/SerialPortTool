package app

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestSpectrumCaptureWorkLimits(t *testing.T) {
	options := SpectrumCaptureOptions{End: 131, FrameSize: 4, Overlap: 3, SampleRate: 4, Spectrum: SpectrumOptions{Window: WindowRectangular}}
	samples := make([]float64, 132)
	frames, err := AnalyzeSpectrumCapture(samples, options)
	if err != nil || len(frames) != maxSpectrumCaptureFrames {
		t.Fatalf("limit: %d frames, %v", len(frames), err)
	}
	options.End++
	if frames, err = AnalyzeSpectrumCapture(samples, options); err == nil || frames != nil || !strings.Contains(err.Error(), "128 windows") {
		t.Fatalf("over limit: %v, %v", frames, err)
	}
	options.FrameSize, options.End = 4096, 4096
	if frames, err = AnalyzeSpectrumCapture(make([]float64, 4096), options); err == nil || frames != nil {
		t.Fatalf("oversized FFT accepted: %v", err)
	}
}

func TestSpectrumLiveWorkLimit(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Overlap = "8", "500", "50"
	m.spectrumApply()
	if s.analyzer == nil {
		t.Fatalf("limit should be accepted: %s", s.Message)
	}
	previous := s.analyzer
	s.Rate = "501"
	m.spectrumApply()
	if s.analyzer != previous || !strings.Contains(s.Message, "每秒 125 窗") {
		t.Fatalf("over limit should preserve settings and explain rejection: %s", s.Message)
	}
}
func TestSpectrumSelectionRejectsExcessiveWindows(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Overlap = "8", "16", "87.5"
	m.ScopeTiming, m.ScopeRate = "固定采样率", s.Rate
	m.ScopeApplyTiming()
	m.spectrumApply()
	for i := 0; i < 136; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	m.ScopeTogglePause()
	s.Start, s.End = "0", "135"
	m.spectrumSelection()
	if !strings.Contains(s.Message, "最多支持 128 窗") {
		t.Fatalf("selection should be rejected: %s", s.Message)
	}
}

func TestSpectrumCaptureLocatesTransient(t *testing.T) {
	const size = 64
	samples := make([]float64, 256)
	for i := 96; i < 160; i++ {
		samples[i] = math.Sin(2 * math.Pi * 8 * float64(i) / size)
	}
	frames, err := AnalyzeSpectrumCapture(samples, SpectrumCaptureOptions{Start: 32, End: 224, FrameSize: size, Overlap: 32, SampleRate: 64, StartTimeSeconds: 10, Spectrum: SpectrumOptions{Window: WindowRectangular}})
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 5 {
		t.Fatalf("frames = %d", len(frames))
	}
	for i, frame := range frames {
		if frame.Start != 32+i*32 || frame.TimeSeconds != 10+(float64(frame.Start)+31.5)/64 {
			t.Fatalf("frame %d: %+v", i, frame)
		}
		if frame.Spectrum.Frequencies[8] != 8 {
			t.Fatal(frame.Spectrum.Frequencies)
		}
	}
	if frames[0].Spectrum.Amplitudes[8] > 1e-10 || math.Abs(frames[2].Spectrum.Amplitudes[8]-1) > 1e-10 || frames[4].Spectrum.Amplitudes[8] > 1e-10 {
		t.Fatal("transient not localized")
	}
}

func TestSpectrumCaptureBoundariesAndInvalid(t *testing.T) {
	values := make([]float64, 12)
	opts := SpectrumCaptureOptions{Start: 2, End: 10, FrameSize: 8, SampleRate: 8, Spectrum: SpectrumOptions{Window: WindowHann}}
	frames, err := AnalyzeSpectrumCapture(values, opts)
	if err != nil || len(frames) != 1 || frames[0].Start != 2 {
		t.Fatalf("exact fit: %v %v", frames, err)
	}
	opts.End = 12
	opts.Overlap = 7
	frames, err = AnalyzeSpectrumCapture(values, opts)
	if err != nil || len(frames) != 3 || frames[2].Start != 4 {
		t.Fatalf("max overlap: %v %v", frames, err)
	}
	opts.Overlap = 0
	frames, err = AnalyzeSpectrumCapture(values, opts)
	if err != nil || len(frames) != 1 {
		t.Fatalf("partial tail: %v %v", frames, err)
	}
	bad := []SpectrumCaptureOptions{opts, opts, opts, opts, opts, opts, opts, opts, opts}
	bad[0].Start = -1
	bad[1].End = 13
	bad[2].End = 9
	bad[3].FrameSize = 3
	bad[4].Overlap = 8
	bad[5].Overlap = -1
	bad[6].SampleRate = math.NaN()
	bad[7].StartTimeSeconds = math.Inf(1)
	bad[8].Spectrum.Window = "invalid"
	for i, o := range bad {
		if result, err := AnalyzeSpectrumCapture(values, o); err == nil || result != nil {
			t.Errorf("invalid case %d accepted", i)
		}
	}
	values[11] = math.NaN() // unused trailing sample is still in the selection
	if _, err := AnalyzeSpectrumCapture(values, opts); err == nil {
		t.Fatal("accepted invalid trailing sample")
	}
	values[11] = 0
	values[0] = math.NaN() // outside the selection
	if _, err := AnalyzeSpectrumCapture(values, opts); err != nil {
		t.Fatal(err)
	}
	opts.SampleRate = math.SmallestNonzeroFloat64
	if _, err := AnalyzeSpectrumCapture(values, opts); err == nil {
		t.Fatal("accepted overflowing time")
	}
}
