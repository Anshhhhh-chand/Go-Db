package bloom

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"math"
)

type Filter struct {
	bits []byte
	m    uint32
	k    uint32
}

func New(n int, p float64) *Filter {
	if n < 1 {
		n = 1
	}
	if p <= 0 || p >= 1 {
		p = 0.01
	}

	ln2 := math.Ln2
	m := uint32(math.Ceil(-float64(n) * math.Log(p) / (ln2 * ln2)))
	if m < 1 {
		m = 1
	}
	k := uint32(math.Round(float64(m) / float64(n) * ln2))
	if k < 1 {
		k = 1
	}
	return &Filter{bits: make([]byte, (m+7)/8), m: m, k: k}
}

func hashes(key []byte) (h1, h2 uint32) {
	h := fnv.New64a()
	h.Write(key)
	sum := h.Sum64()
	return uint32(sum), uint32(sum >> 32)
}

func (f *Filter) Add(key []byte) {
	h1, h2 := hashes(key)
	for i := uint32(0); i < f.k; i++ {
		bit := (h1 + i*h2) % f.m
		f.bits[bit/8] |= 1 << (bit % 8)
	}
}

func (f *Filter) MayContain(key []byte) bool {
	h1, h2 := hashes(key)
	for i := uint32(0); i < f.k; i++ {
		bit := (h1 + i*h2) % f.m
		if f.bits[bit/8]&(1<<(bit%8)) == 0 {
			return false
		}
	}
	return true
}

func (f *Filter) Marshal() []byte {
	out := make([]byte, 8+len(f.bits))
	binary.BigEndian.PutUint32(out[0:], f.m)
	binary.BigEndian.PutUint32(out[4:], f.k)
	copy(out[8:], f.bits)
	return out
}

func Unmarshal(b []byte) (*Filter, error) {
	if len(b) < 8 {
		return nil, fmt.Errorf("bloom: buffer too short: %d bytes", len(b))
	}
	m := binary.BigEndian.Uint32(b[0:])
	k := binary.BigEndian.Uint32(b[4:])
	bits := make([]byte, len(b)-8)
	copy(bits, b[8:])
	if int((m+7)/8) != len(bits) {
		return nil, fmt.Errorf("bloom: bit length mismatch: m=%d implies %d bytes, got %d", m, (m+7)/8, len(bits))
	}
	return &Filter{bits: bits, m: m, k: k}, nil
}
