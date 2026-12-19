package wal

import (
	"bufio"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"

	"github.com/ronitraj/godb/internal/keys"
)

var crcTable = crc32.MakeTable(crc32.Castagnoli)

type Record struct {
	Seq   keys.SeqNum
	Kind  keys.Kind
	Key   []byte
	Value []byte
}

type Writer struct {
	f  *os.File
	bw *bufio.Writer
}

func Create(path string) (*Writer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}
	return &Writer{f: f, bw: bufio.NewWriter(f)}, nil
}

func (w *Writer) Append(r Record) error {
	payloadLen := 8 + 1 + 4 + len(r.Key) + 4 + len(r.Value)
	buf := make([]byte, 4+payloadLen+4)

	binary.BigEndian.PutUint32(buf[0:], uint32(payloadLen))
	p := buf[4 : 4+payloadLen]
	binary.BigEndian.PutUint64(p[0:], uint64(r.Seq))
	p[8] = byte(r.Kind)
	binary.BigEndian.PutUint32(p[9:], uint32(len(r.Key)))
	n := 13 + copy(p[13:], r.Key)
	binary.BigEndian.PutUint32(p[n:], uint32(len(r.Value)))
	copy(p[n+4:], r.Value)

	crc := crc32.Checksum(p, crcTable)
	binary.BigEndian.PutUint32(buf[4+payloadLen:], crc)

	_, err := w.bw.Write(buf)
	return err
}

func (w *Writer) Sync() error {
	if err := w.bw.Flush(); err != nil {
		return err
	}
	return w.f.Sync()
}

func (w *Writer) Close() error {
	if err := w.Sync(); err != nil {
		w.f.Close()
		return err
	}
	return w.f.Close()
}

func Replay(path string, fn func(Record) error) error {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()

	br := bufio.NewReader(f)
	var lenBuf [4]byte
	for {
		if _, err := io.ReadFull(br, lenBuf[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		payloadLen := binary.BigEndian.Uint32(lenBuf[:])
		frame := make([]byte, int(payloadLen)+4)
		if _, err := io.ReadFull(br, frame); err != nil {
			return nil
		}
		payload := frame[:payloadLen]
		crc := binary.BigEndian.Uint32(frame[payloadLen:])
		if crc32.Checksum(payload, crcTable) != crc {
			return nil
		}
		rec, ok := decode(payload)
		if !ok {
			return nil
		}
		if err := fn(rec); err != nil {
			return err
		}
	}
}

func decode(p []byte) (Record, bool) {
	if len(p) < 13 {
		return Record{}, false
	}
	seq := keys.SeqNum(binary.BigEndian.Uint64(p[0:]))
	kind := keys.Kind(p[8])
	klen := binary.BigEndian.Uint32(p[9:])
	if uint32(len(p)) < 13+klen+4 {
		return Record{}, false
	}
	key := append([]byte(nil), p[13:13+klen]...)
	rest := p[13+klen:]
	vlen := binary.BigEndian.Uint32(rest[0:])
	if uint32(len(rest)) < 4+vlen {
		return Record{}, false
	}
	val := append([]byte(nil), rest[4:4+vlen]...)
	return Record{Seq: seq, Kind: kind, Key: key, Value: val}, true
}
