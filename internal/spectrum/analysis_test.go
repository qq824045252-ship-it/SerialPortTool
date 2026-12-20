package spectrum

import (
	"math"
	"sync"
	"testing"
)

func TestSpectrumSineAndDCOffset(t *testing.T) {
	const n, bin, rate, amplitude = 1024, 37, 4096.0, 2.5
	a, err := NewSpectrumAnalyzer(n, rate)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]float64, n)
	for i := range samples {
		samples[i] = 12 + amplitude*math.Sin(2*math.Pi*bin*float64(i)/n)
	}
	got, err := a.Analyze(samples)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Amplitudes) != n/2+1 || got.Frequencies[bin] != bin*rate/n {
		t.Fatalf("unexpected bins: length=%d frequency=%g", len(got.Amplitudes), got.Frequencies[bin])
	}
	if math.Abs(got.Amplitudes[bin]-amplitude) > 1e-10 {
		t.Fatalf("peak = %g", got.Amplitudes[bin])
	}
	if math.Abs(got.Amplitudes[0]) > 1e-10 {
		t.Fatalf("DC = %g", got.Amplitudes[0])
	}
	// A periodic Hann window puts half the peak amplitude in adjacent bins.
	if math.Abs(got.Amplitudes[bin-1]-amplitude/2) > 1e-10 || math.Abs(got.Amplitudes[bin+1]-amplitude/2) > 1e-10 {
		t.Fatalf("Hann adjacent amplitudes = %g, %g", got.Amplitudes[bin-1], got.Amplitudes[bin+1])
	}
	if samples[0] != 12 {
		t.Fatal("input was modified")
	}
}

func TestSpectrumNyquistAndReuse(t *testing.T) {
	const n = 128
	a, err := NewSpectrumAnalyzer(n, 1280)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]float64, n)
	for i := range samples {
		if i%2 == 0 {
			samples[i] = 3
		} else {
			samples[i] = -3
		}
	}
	first, err := a.Analyze(samples)
	if err != nil {
		t.Fatal(err)
	}
	if first.Frequencies[n/2] != 640 || math.Abs(first.Amplitudes[n/2]-3) > 1e-10 {
		t.Fatalf("Nyquist = %g Hz, amplitude %g", first.Frequencies[n/2], first.Amplitudes[n/2])
	}
	for i := range samples {
		samples[i] = 7
	}
	second, err := a.Analyze(samples)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range second.Amplitudes {
		if v > 1e-10 {
			t.Fatalf("constant frame spectrum = %v", second.Amplitudes)
		}
	}
	if math.Abs(first.Amplitudes[n/2]-3) > 1e-10 {
		t.Fatal("later frame mutated previous result")
	}
}

func TestSpectrumOutputsIndependentAndConcurrent(t *testing.T) {
	const n = 128
	a, err := NewSpectrumAnalyzer(n, 1024)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]float64, n)
	for i := range samples {
		samples[i] = math.Sin(2 * math.Pi * 7 * float64(i) / n)
	}
	first, err := a.Analyze(samples)
	if err != nil {
		t.Fatal(err)
	}
	outputs := [][]float64{first.Frequencies, first.Amplitudes, first.RMS, first.PSD, first.ASD}
	for i, output := range outputs {
		if cap(output) != len(output) {
			t.Fatalf("output %d has excess capacity", i)
		}
		if i+1 < len(outputs) {
			next := outputs[i+1][0]
			output = append(output, 12345)
			if outputs[i+1][0] != next {
				t.Fatalf("append to output %d changed output %d", i, i+1)
			}
		}
	}
	want := first.Amplitudes[7]
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := a.Analyze(samples)
			if err != nil || got.Amplitudes[7] != want {
				t.Errorf("concurrent analysis: amplitude=%v error=%v", got.Amplitudes, err)
			}
		}()
	}
	wg.Wait()
	if first.Amplitudes[7] != want {
		t.Fatal("concurrent analyses changed prior result")
	}
}

func TestSpectrumRejectsInvalidInput(t *testing.T) {
	for _, size := range []int{-1, 0, 2, 3, 6} {
		if _, err := NewSpectrumAnalyzer(size, 100); err == nil {
			t.Fatalf("accepted size %d", size)
		}
	}
	for _, rate := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if _, err := NewSpectrumAnalyzer(8, rate); err == nil {
			t.Fatalf("accepted rate %g", rate)
		}
	}
	a, _ := NewSpectrumAnalyzer(8, 100)
	for _, frame := range [][]float64{nil, {1, 2}, {0, 0, 0, math.NaN(), 0, 0, 0, 0}, {0, 0, 0, math.Inf(-1), 0, 0, 0, 0}, {math.MaxFloat64, -math.MaxFloat64, math.MaxFloat64, -math.MaxFloat64, math.MaxFloat64, -math.MaxFloat64, math.MaxFloat64, -math.MaxFloat64}} {
		if _, err := a.Analyze(frame); err == nil {
			t.Fatalf("accepted invalid frame %v", frame)
		}
	}
}
