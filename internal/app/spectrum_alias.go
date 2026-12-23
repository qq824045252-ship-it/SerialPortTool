package app

import (
	"io"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/spectrum"
)

// Aliases keep the app's state orchestration on the pure spectrum package's
// types; all FFT, capture, measurement, export and selection-ring logic lives
// in internal/spectrum with no UI dependency.
type Spectrum = spectrum.Spectrum
type SpectrumWindow = spectrum.SpectrumWindow
type SpectrumOptions = spectrum.SpectrumOptions
type SpectrumAnalyzer = spectrum.SpectrumAnalyzer
type SpectrumCaptureOptions = spectrum.SpectrumCaptureOptions
type SpectrumCaptureFrame = spectrum.SpectrumCaptureFrame
type SpectrumPeak = spectrum.SpectrumPeak
type SpectrumExportParams = spectrum.SpectrumExportParams
type selectionCapture = spectrum.SelectionCapture
type selectionCaptureFrame = spectrum.SelectionFrame
type SpectrumDecimator = spectrum.Decimator

const (
	WindowRectangular    = spectrum.WindowRectangular
	WindowHann           = spectrum.WindowHann
	WindowBlackmanHarris = spectrum.WindowBlackmanHarris
	WindowFlatTop        = spectrum.WindowFlatTop

	maxSpectrumCaptureFrames    = spectrum.MaxCaptureFrames
	maxSpectrumCaptureFrameSize = spectrum.MaxCaptureFrameSize
	selectionCaptureCapacity    = spectrum.SelectionCaptureCapacity
)

func NewSpectrumAnalyzer(size int, sampleRate float64) (*SpectrumAnalyzer, error) {
	return spectrum.NewSpectrumAnalyzer(size, sampleRate)
}

func NewSpectrumAnalyzerWithOptions(size int, sampleRate float64, options SpectrumOptions) (*SpectrumAnalyzer, error) {
	return spectrum.NewSpectrumAnalyzerWithOptions(size, sampleRate, options)
}

func AnalyzeSpectrumCapture(samples []float64, options SpectrumCaptureOptions) ([]SpectrumCaptureFrame, error) {
	return spectrum.AnalyzeSpectrumCapture(samples, options)
}

func AnalyzeZeroPadded(samples []float64, paddedSize int, sampleRate float64, options SpectrumOptions) (Spectrum, error) {
	return spectrum.AnalyzeZeroPadded(samples, paddedSize, sampleRate, options)
}

func WriteSpectrumCSV(w io.Writer, s Spectrum, params SpectrumExportParams) error {
	return spectrum.WriteSpectrumCSV(w, s, params)
}

func spectrumCaptureFrameCount(length, size, overlap int) (int, error) {
	return spectrum.CaptureFrameCount(length, size, overlap)
}

func spectrumNextFrameSize(size int) int { return spectrum.NextFrameSize(size) }

func spectrumDecimationPlan(sampleRate, spanHz float64) (int, float64) {
	return spectrum.DecimationPlan(sampleRate, spanHz)
}

func newSpectrumDecimator(factor int) (*SpectrumDecimator, error) {
	return spectrum.NewDecimator(factor)
}

func spectrumFloat(v float64) string     { return spectrum.FormatFloat(v) }
func finiteSpectrumValue(v float64) bool { return spectrum.FiniteValue(v) }

func newSelectionCapture(capacity int) *selectionCapture {
	return spectrum.NewSelectionCapture(capacity)
}
