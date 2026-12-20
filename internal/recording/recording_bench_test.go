package recording

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkRecorder20Channels measures a complete recording of 1000 samples
// with 20 channels: create, append, commit the final batch and checkpoint.
func BenchmarkRecorder20Channels(b *testing.B) {
	meta := Metadata{Channels: make([]Channel, 20), TimeBase: "host"}
	for i := range meta.Channels {
		meta.Channels[i] = Channel{Name: fmt.Sprintf("CH%d", i+1)}
	}
	samples := make([]Sample, 1000)
	at := time.Unix(1700000000, 0)
	for i := range samples {
		values := make([]*float64, 20)
		for c := range values {
			v := float64(i%1000) + float64(c)*0.25
			values[c] = &v
		}
		samples[i] = Sample{Time: at.Add(time.Duration(i) * time.Millisecond), Values: values}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		path := filepath.Join(b.TempDir(), fmt.Sprintf("capture-%d.db", i))
		w, err := Start(path, meta, 1024)
		if err != nil {
			b.Fatal(err)
		}
		for j := range samples {
			if err := w.Append(samples[j]); err != nil {
				b.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRawRecorder4Mbaud measures one second of 4 Mbaud traffic (100 chunks
// of 4 KiB, about 400 KB/s) written to a raw recording database, including
// creation, batched commits and close.
func BenchmarkRawRecorder4Mbaud(b *testing.B) {
	const (
		chunks     = 100
		chunkBytes = 4096
	)
	chunk := make([]byte, chunkBytes)
	at := time.Unix(1700000000, 0)
	b.SetBytes(chunks * chunkBytes)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		path := filepath.Join(b.TempDir(), fmt.Sprintf("raw-%d.db", i))
		w, err := StartRaw(path, 1024)
		if err != nil {
			b.Fatal(err)
		}
		for j := 0; j < chunks; j++ {
			if err := w.AppendRaw(chunk, at.Add(time.Duration(j)*10*time.Millisecond), false, 0); err != nil {
				b.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			b.Fatal(err)
		}
	}
}
