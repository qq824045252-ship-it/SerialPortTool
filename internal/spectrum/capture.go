package spectrum

import (
	"errors"
	"fmt"
	"math"
)

const (
	// Bound both the returned spectra and the synchronous work performed by callers.
	MaxCaptureFrames    = 128
	MaxCaptureFrameSize = 16384
)

// CaptureFrameCount reports how many frames a capture selection produces,
// enforcing the same bounds as AnalyzeSpectrumCapture.
func CaptureFrameCount(length, size, overlap int) (int, error) {
	return spectrumCaptureFrameCount(length, size, overlap)
}

// spectrumCaptureFrameSize validates a requested frame size and rounds it up
// to the next power of two, matching the live analyzer's input handling.
func spectrumCaptureFrameSize(size int) (int, error) {
	if size < 4 || size > MaxCaptureFrameSize {
		return 0, fmt.Errorf("spectrum capture frame size must be from 4 to %d", MaxCaptureFrameSize)
	}
	return NextFrameSize(size), nil
}

func spectrumCaptureFrameCount(length, size, overlap int) (int, error) {
	effective, err := spectrumCaptureFrameSize(size)
	if err != nil {
		return 0, err
	}
	size = effective
	if overlap < 0 || overlap >= size {
		return 0, errors.New("invalid spectrum capture overlap")
	}
	if length < size {
		return 0, errors.New("spectrum capture selection is shorter than a frame")
	}
	count := 1 + (length-size)/(size-overlap)
	if count > MaxCaptureFrames {
		return 0, fmt.Errorf("spectrum capture exceeds the limit of %d windows; shorten the selection or reduce overlap", MaxCaptureFrames)
	}
	return count, nil
}

// SpectrumCaptureOptions describes a half-open selection [Start, End) in the
// input samples. StartTimeSeconds is the time of input sample zero, in seconds
// on a caller-defined time base. Overlap is the number of samples shared by
// consecutive FFT frames; incomplete trailing frames are omitted.
type SpectrumCaptureOptions struct {
	Start, End       int
	FrameSize        int
	Overlap          int
	SampleRate       float64
	StartTimeSeconds float64
	Spectrum         SpectrumOptions
}

// SpectrumCaptureFrame is one complete frame. Start is its index in the input,
// and TimeSeconds is the center of its first and last sample timestamps.
type SpectrumCaptureFrame struct {
	Start       int
	TimeSeconds float64
	Spectrum    Spectrum
}

// AnalyzeSpectrumCapture computes a time series of one-sided spectra for a
// contiguous, uniformly sampled selection. All selected samples must be finite,
// including any unused trailing samples. An invalid selection or calculation
// returns an error and no partial result. Frequencies are in each Spectrum.
func AnalyzeSpectrumCapture(samples []float64, options SpectrumCaptureOptions) ([]SpectrumCaptureFrame, error) {
	if options.Start < 0 || options.End > len(samples) || options.End <= options.Start {
		return nil, errors.New("invalid spectrum capture selection")
	}
	frameSize, err := spectrumCaptureFrameSize(options.FrameSize)
	if err != nil {
		return nil, err
	}
	count, err := spectrumCaptureFrameCount(options.End-options.Start, frameSize, options.Overlap)
	if err != nil {
		return nil, err
	}
	if math.IsNaN(options.StartTimeSeconds) || math.IsInf(options.StartTimeSeconds, 0) {
		return nil, errors.New("invalid spectrum capture time base")
	}
	analyzer, err := NewSpectrumAnalyzerWithOptions(frameSize, options.SampleRate, options.Spectrum)
	if err != nil {
		return nil, err
	}
	for _, sample := range samples[options.Start:options.End] {
		if math.IsNaN(sample) || math.IsInf(sample, 0) {
			return nil, errors.New("spectrum capture samples must be finite")
		}
	}
	hop := frameSize - options.Overlap
	frames := make([]SpectrumCaptureFrame, 0, count)
	for i := 0; i < count; i++ {
		start := options.Start + i*hop
		t := options.StartTimeSeconds + (float64(start)+float64(frameSize-1)/2)/options.SampleRate
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return nil, errors.New("spectrum capture time overflow")
		}
		spectrum, err := analyzer.Analyze(samples[start : start+frameSize])
		if err != nil {
			return nil, fmt.Errorf("spectrum capture frame at %d: %w", start, err)
		}
		frames = append(frames, SpectrumCaptureFrame{Start: start, TimeSeconds: t, Spectrum: spectrum})
	}
	return frames, nil
}
