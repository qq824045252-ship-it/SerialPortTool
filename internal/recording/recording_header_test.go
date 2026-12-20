package recording

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestMetadataRoundTripAndChannelCount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recording.db")
	w, err := Start(path, Metadata{
		Channels: []Channel{{Name: "voltage", Unit: "V"}, {Name: "current", Unit: "A"}},
		TimeBase: "host",
		Device:   []byte(`{"serial":"abc"}`),
		Settings: []byte(`{"rate":100}`),
	}, 8)
	if err != nil {
		t.Fatal(err)
	}
	v := 3.0
	if err := w.Append(Sample{Time: time.Now(), Values: []*float64{&v, nil}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Metadata.Channels) != 2 || r.Metadata.Channels[1] != (Channel{Name: "current", Unit: "A"}) {
		t.Fatalf("channels: %+v", r.Metadata.Channels)
	}
	if string(r.Metadata.Device) != `{"serial":"abc"}` || string(r.Metadata.Settings) != `{"rate":100}` {
		t.Fatalf("metadata: %+v", r.Metadata)
	}
	s, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Values) != 2 || s.Values[0] == nil || *s.Values[0] != 3 || s.Values[1] != nil {
		t.Fatalf("sample: %+v", s)
	}
	r.Close()

	// A channel row removed from the database no longer matches the declared
	// channel_count and must be rejected instead of returning a half schema.
	db := openTestDB(t, path)
	if _, err := db.Exec(`DELETE FROM channels WHERE channel_index = 1`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err := Open(path); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("missing channel accepted: %v", err)
	}
}
