package uid

import (
	"crypto/rand"
	"fmt"
	"io"
)

// New returns a random UUID v4. Panics if the OS CSPRNG fails — a silently
// weak/near-zero UUID is worse than a crash, because these ids are
// security-relevant (tokens, session ids, join links) everywhere.
func New() string {
	return newFromRand(rand.Reader)
}

// newFromRand builds the UUID v4 from an explicit entropy source so tests can
// feed deterministic (and failing) readers.
func newFromRand(r io.Reader) string {
	b := make([]byte, 16)
	if _, err := io.ReadFull(r, b); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
