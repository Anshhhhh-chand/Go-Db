package keys

import (
	"encoding/binary"
	"fmt"
)

type Kind uint8

const (
	KindDelete Kind = 0

	KindSet Kind = 1
)

func (k Kind) String() string {
	switch k {
	case KindDelete:
		return "DELETE"
	case KindSet:
		return "SET"
	default:
		return fmt.Sprintf("Kind(%d)", uint8(k))
	}
}

const trailerLen = 9

type SeqNum uint64

type InternalKey struct {
	UserKey []byte
	Seq     SeqNum
	Kind    Kind
}

func Encode(ik InternalKey) []byte {
	buf := make([]byte, len(ik.UserKey)+trailerLen)
	n := copy(buf, ik.UserKey)

	binary.BigEndian.PutUint64(buf[n:], ^uint64(ik.Seq))
	buf[n+8] = byte(ik.Kind)
	return buf
}

func EncodeInto(dst, userKey []byte, seq SeqNum, kind Kind) []byte {
	dst = append(dst, userKey...)
	var trailer [trailerLen]byte
	binary.BigEndian.PutUint64(trailer[:8], ^uint64(seq))
	trailer[8] = byte(kind)
	return append(dst, trailer[:]...)
}

func Decode(b []byte) (InternalKey, error) {
	if len(b) < trailerLen {
		return InternalKey{}, fmt.Errorf("keys: internal key too short: %d bytes", len(b))
	}
	split := len(b) - trailerLen
	inverted := binary.BigEndian.Uint64(b[split : split+8])
	return InternalKey{
		UserKey: b[:split],
		Seq:     SeqNum(^inverted),
		Kind:    Kind(b[split+8]),
	}, nil
}

func UserKey(b []byte) []byte {
	return b[:len(b)-trailerLen]
}

func Compare(a, b []byte) int {
	aSplit, bSplit := len(a)-trailerLen, len(b)-trailerLen
	if c := bytewiseCompare(a[:aSplit], b[:bSplit]); c != 0 {
		return c
	}

	return bytewiseCompare(a[aSplit:], b[bSplit:])
}

func bytewiseCompare(a, b []byte) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	default:
		return 0
	}
}
