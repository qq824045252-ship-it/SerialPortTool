package app

import (
	"fmt"
	"math"
	"testing"
	"time"
)

var benchmarkScopeFrames []ScopeFrame
var benchmarkScopeMeasurement ScopeMeasurements
var benchmarkSpectrum Spectrum
var benchmarkCapture []SpectrumCaptureFrame

func BenchmarkInstrumentScope(b *testing.B) {
	for _, channels := range []int{1, 20} {
		b.Run(fmt.Sprintf("AddFrame/channels=%d", channels), func(b *testing.B) {
			o, err := NewMultiChannelOscilloscope(2048, channels)
			if err != nil {
				b.Fatal(err)
			}
			frame := ScopeFrame{Time: time.Unix(1700000000, 0), Values: make([]float64, channels)}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if !o.AddFrame(frame) {
					b.Fatal("frame rejected")
				}
			}
		})
		b.Run(fmt.Sprintf("SnapshotAndMeasurement/channels=%d", channels), func(b *testing.B) {
			o, err := NewMultiChannelOscilloscope(2048, channels)
			if err != nil {
				b.Fatal(err)
			}
			frame := ScopeFrame{Values: make([]float64, channels)}
			for i := 0; i < 2048; i++ {
				frame.Time = time.Unix(1700000000, int64(i)*int64(time.Millisecond))
				for ch := range frame.Values {
					frame.Values[ch] = math.Sin(2*math.Pi*float64(i)/32 + float64(ch))
				}
				if !o.AddFrame(frame) {
					b.Fatal("frame rejected")
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				benchmarkScopeFrames = o.Frames()
				var ok bool
				benchmarkScopeMeasurement, ok = o.Measurements(0)
				if !ok {
					b.Fatal("measurement unavailable")
				}
			}
		})
	}
}

func BenchmarkInstrumentSpectrum(b *testing.B) {
	for _, size := range []int{256, 2048} {
		b.Run(fmt.Sprintf("Analyze/n=%d", size), func(b *testing.B) {
			a, err := NewSpectrumAnalyzer(size, 500)
			if err != nil {
				b.Fatal(err)
			}
			samples := benchmarkSignal(size)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				benchmarkSpectrum, err = a.Analyze(samples)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	for _, tc := range []struct{ size, overlap, windows int }{{256, 128, 8}, {2048, 1024, 128}} {
		b.Run(fmt.Sprintf("Capture/n=%d/overlap=%d/windows=%d", tc.size, tc.overlap, tc.windows), func(b *testing.B) {
			length := tc.size + (tc.windows-1)*(tc.size-tc.overlap)
			samples := benchmarkSignal(length)
			options := SpectrumCaptureOptions{End: length, FrameSize: tc.size, Overlap: tc.overlap, SampleRate: 500, Spectrum: SpectrumOptions{Window: WindowHann, RemoveDC: true}}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var err error
				benchmarkCapture, err = AnalyzeSpectrumCapture(samples, options)
				if err != nil || len(benchmarkCapture) != tc.windows {
					b.Fatalf("capture: %v, windows %d", err, len(benchmarkCapture))
				}
			}
		})
	}
}

func benchmarkSignal(size int) []float64 {
	samples := make([]float64, size)
	for i := range samples {
		samples[i] = math.Sin(2*math.Pi*float64(i)/32) + .2*math.Sin(2*math.Pi*float64(i)/7)
	}
	return samples
}
