package id

import (
	"crypto/rand"
	"sync"
	"time"
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var (
	mu     sync.Mutex
	lastMs uint64
	lastR  [10]byte
)

// NewULID generates a monotonic, lexicographically sortable 26-char ULID for now (UTC).
func NewULID() string {
	return NewULIDAt(time.Now().UTC().UnixMilli())
}

// NewULIDAt generates a 26-char ULID anchored to the given UTC millisecond timestamp.
func NewULIDAt(tsMs int64) string {
	if tsMs < 0 {
		tsMs = 0
	}
	ms := uint64(tsMs)

	mu.Lock()
	var r [10]byte
	if ms == lastMs {
		r = lastR
		// Increment 80-bit random portion monotonically within the same millisecond.
		for i := 9; i >= 0; i-- {
			r[i]++
			if r[i] != 0 {
				break
			}
		}
	} else {
		_, _ = rand.Read(r[:])
		lastMs = ms
	}
	lastR = r
	mu.Unlock()

	var out [26]byte
	// 48-bit timestamp -> 10 Crockford chars
	out[0] = crockford[(ms>>45)&0x1F]
	out[1] = crockford[(ms>>40)&0x1F]
	out[2] = crockford[(ms>>35)&0x1F]
	out[3] = crockford[(ms>>30)&0x1F]
	out[4] = crockford[(ms>>25)&0x1F]
	out[5] = crockford[(ms>>20)&0x1F]
	out[6] = crockford[(ms>>15)&0x1F]
	out[7] = crockford[(ms>>10)&0x1F]
	out[8] = crockford[(ms>>5)&0x1F]
	out[9] = crockford[ms&0x1F]

	// 80-bit entropy -> 16 Crockford chars
	out[10] = crockford[(r[0]>>3)&0x1F]
	out[11] = crockford[((r[0]<<2)|(r[1]>>6))&0x1F]
	out[12] = crockford[(r[1]>>1)&0x1F]
	out[13] = crockford[((r[1]<<4)|(r[2]>>4))&0x1F]
	out[14] = crockford[((r[2]<<1)|(r[3]>>7))&0x1F]
	out[15] = crockford[(r[3]>>2)&0x1F]
	out[16] = crockford[((r[3]<<3)|(r[4]>>5))&0x1F]
	out[17] = crockford[r[4]&0x1F]
	out[18] = crockford[(r[5]>>3)&0x1F]
	out[19] = crockford[((r[5]<<2)|(r[6]>>6))&0x1F]
	out[20] = crockford[(r[6]>>1)&0x1F]
	out[21] = crockford[((r[6]<<4)|(r[7]>>4))&0x1F]
	out[22] = crockford[((r[7]<<1)|(r[8]>>7))&0x1F]
	out[23] = crockford[(r[8]>>2)&0x1F]
	out[24] = crockford[((r[8]<<3)|(r[9]>>5))&0x1F]
	out[25] = crockford[r[9]&0x1F]

	return string(out[:])
}
