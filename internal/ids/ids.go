// Package ids generates UUIDv7 identifiers (time-ordered, globally unique).
package ids

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"sync"
	"time"
)

var (
	mu     sync.Mutex
	lastMs int64
	seq    uint16
)

// New returns a UUIDv7 string. IDs created in the same process are strictly increasing.
func New() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Errorf("ids: read random: %w", err))
	}

	mu.Lock()
	ms := time.Now().UnixMilli()
	if ms <= lastMs {
		ms = lastMs
		seq++
		if seq > 0x0fff {
			// Counter exhausted: borrow the next millisecond to stay ordered.
			ms++
			lastMs = ms
			seq = 0
		}
	} else {
		lastMs = ms
		seq = binary.BigEndian.Uint16(b[6:8]) & 0x07ff
	}
	s := seq
	mu.Unlock()

	b[0] = byte(ms >> 40)
	b[1] = byte(ms >> 32)
	b[2] = byte(ms >> 24)
	b[3] = byte(ms >> 16)
	b[4] = byte(ms >> 8)
	b[5] = byte(ms)
	// 12-bit counter keeps ordering within the same millisecond.
	b[6] = 0x70 | byte(s>>8)&0x0f
	b[7] = byte(s)
	b[8] = b[8]&0x3f | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
