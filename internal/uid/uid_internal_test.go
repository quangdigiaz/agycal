package uid

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"testing"
)

var internalUUIDRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// A deterministic reader must produce deterministic bytes, and the version/variant
// bits must be stamped on top of them — not on zeros.
func TestNewFromRand_deterministic(t *testing.T) {
	src := bytes.Repeat([]byte{0x0b}, 16)
	id := newFromRand(bytes.NewReader(src))
	// index 6 carries the version nibble: 0x0b -> 0x4b; index 8 the variant: 0x0b -> 0x8b.
	want := "0b0b0b0b-0b0b-4b0b-8b0b-0b0b0b0b0b0b"
	if id != want {
		t.Errorf("newFromRand() = %q; want %q", id, want)
	}
	if !internalUUIDRE.MatchString(id) {
		t.Errorf("newFromRand() = %q; want UUID v4 format", id)
	}
}

// A failing entropy source must panic, not emit a near-zero UUID.
func TestNewFromRand_panicsOnError(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("newFromRand did not panic on a failing reader")
		}
	}()
	_ = newFromRand(failReader{})
}

// A short read must be retried (io.ReadFull semantics), not treated as entropy.
func TestNewFromRand_partialReads(t *testing.T) {
	src := bytes.Repeat([]byte{0xcd}, 16)
	id := newFromRand(&trickleReader{r: bytes.NewReader(src), chunk: 3})
	if !internalUUIDRE.MatchString(id) {
		t.Errorf("newFromRand() = %q; want UUID v4 format", id)
	}
}

type failReader struct{}

func (failReader) Read([]byte) (int, error) { return 0, errors.New("rng broken") }

// trickleReader returns at most chunk bytes per Read call.
type trickleReader struct {
	r     io.Reader
	chunk int
}

func (t *trickleReader) Read(p []byte) (int, error) {
	if len(p) > t.chunk {
		p = p[:t.chunk]
	}
	return t.r.Read(p)
}
