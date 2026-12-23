package spectrum

import (
	"math"
	"strings"
	"testing"
)

func TestSpectrumCaptureWorkLimits(t *testing.T) {
	options := SpectrumCaptureOptions{End: 131, FrameSize: 4, Overlap: 3, SampleRate: 4, Spectrum: SpectrumOptions{Window: WindowRectangular}}
	samples := make([]float64, 132)
	frames, err := AnalyzeSpectrumCapture(samples, options)
	if err != nil || len(frames) != MaxCaptureFrames {
		t.Fatalf("limit: %d frames, %v", len(frames), err)
	}
	options.End++
	if frames, err = AnalyzeSpectrumCapture(samples, options); err == nil || frames != nil || !strings.Contains(err.Error(), "128 windows") {
		t.Fatalf("over limit: %v, %v", frames, err)
	}
	options.FrameSize, options.End, options.Overlap = 4096, 4096, 0
	if frames, err = AnalyzeSpectrumCapture(make([]float64, 4096), options); err != nil || len(frames) != 1 {
		t.Fatalf("4096-point capture rejected: %v, %d", err, len(frames))
	}
	options.FrameSize, options.End = MaxCaptureFrameSize+1, MaxCaptureFrameSize+1
	if frames, err = AnalyzeSpectrumCapture(make([]float64, options.End), options); err == nil || frames != nil {
		t.Fatalf("oversized FFT accepted: %v", err)
	}
}

func TestSpectrumCaptureRoundsNonPowerOfTwoFrameUp(t *testing.T) {
	samples := make([]float64, 4096)
	opts := SpectrumCaptureOptions{End: len(samples), FrameSize: 3000, SampleRate: 4096, Spectrum: SpectrumOptions{Window: WindowRectangular}}
	frames, err := AnalyzeSpectrumCapture(samples, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 1 || len(frames[0].Spectrum.Frequencies) != 4096/2+1 {
		t.Fatalf("frames=%d bins=%d", len(frames), len(frames[0].Spectrum.Frequencies))
	}
	if _, err := CaptureFrameCount(4096, 3000, 0); err != nil {
		t.Fatalf("rounded capture frame count rejected: %v", err)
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
