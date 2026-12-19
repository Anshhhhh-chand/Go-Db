package sstable

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"os"

	"github.com/ronitraj/godb/internal/bloom"
	"github.com/ronitraj/godb/internal/keys"
)

const (
	blockSize   = 4096
	footerLen   = 40
	magic       = 0x676F6462_53535401
	bloomFPRate = 0.01
)

type Writer struct {
	f             *os.File
	bw            *bufio.Writer
	offset        uint64
	block         []byte
	blockFirstKey []byte
	index         []indexEntry
	userKeys      [][]byte
	count         uint64
	lastKey       []byte
}

type indexEntry struct {
	firstKey []byte
	offset   uint64
	length   uint32
}

func NewWriter(path string) (*Writer, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &Writer{f: f, bw: bufio.NewWriter(f)}, nil
}

func (w *Writer) Add(internalKey, value []byte) error {
	if w.lastKey != nil && keys.Compare(internalKey, w.lastKey) <= 0 {
		return fmt.Errorf("sstable: keys added out of order")
	}
	w.lastKey = append(w.lastKey[:0], internalKey...)

	if w.blockFirstKey == nil {
		w.blockFirstKey = append([]byte(nil), internalKey...)
	}
	w.block = appendRecord(w.block, internalKey, value)
	w.userKeys = append(w.userKeys, append([]byte(nil), keys.UserKey(internalKey)...))
	w.count++

	if len(w.block) >= blockSize {
		return w.flushBlock()
	}
	return nil
}

func (w *Writer) flushBlock() error {
	if len(w.block) == 0 {
		return nil
	}
	n, err := w.bw.Write(w.block)
	if err != nil {
		return err
	}
	w.index = append(w.index, indexEntry{
		firstKey: w.blockFirstKey,
		offset:   w.offset,
		length:   uint32(n),
	})
	w.offset += uint64(n)
	w.block = w.block[:0]
	w.blockFirstKey = nil
	return nil
}

func (w *Writer) Finish() error {
	if err := w.flushBlock(); err != nil {
		return err
	}

	indexOff := w.offset
	var indexBuf []byte
	for _, e := range w.index {
		indexBuf = appendUvarintKey(indexBuf, e.firstKey)
		var tmp [12]byte
		binary.BigEndian.PutUint64(tmp[0:], e.offset)
		binary.BigEndian.PutUint32(tmp[8:], e.length)
		indexBuf = append(indexBuf, tmp[:]...)
	}
	if _, err := w.bw.Write(indexBuf); err != nil {
		return err
	}
	indexLen := uint32(len(indexBuf))
	w.offset += uint64(indexLen)

	f := bloom.New(int(w.count), bloomFPRate)
	for _, uk := range w.userKeys {
		f.Add(uk)
	}
	bloomBuf := f.Marshal()
	bloomOff := w.offset
	if _, err := w.bw.Write(bloomBuf); err != nil {
		return err
	}
	bloomLen := uint32(len(bloomBuf))
	w.offset += uint64(bloomLen)

	var footer [footerLen]byte
	binary.BigEndian.PutUint64(footer[0:], indexOff)
	binary.BigEndian.PutUint32(footer[8:], indexLen)
	binary.BigEndian.PutUint64(footer[12:], bloomOff)
	binary.BigEndian.PutUint32(footer[20:], bloomLen)
	binary.BigEndian.PutUint64(footer[24:], w.count)
	binary.BigEndian.PutUint64(footer[32:], magic)
	if _, err := w.bw.Write(footer[:]); err != nil {
		return err
	}

	if err := w.bw.Flush(); err != nil {
		return err
	}
	if err := w.f.Sync(); err != nil {
		return err
	}
	return w.f.Close()
}

func (w *Writer) Count() uint64 { return w.count }

func appendRecord(dst, key, val []byte) []byte {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(key)))
	dst = append(dst, hdr[:]...)
	dst = append(dst, key...)
	binary.BigEndian.PutUint32(hdr[:], uint32(len(val)))
	dst = append(dst, hdr[:]...)
	dst = append(dst, val...)
	return dst
}

func appendUvarintKey(dst, key []byte) []byte {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(key)))
	dst = append(dst, hdr[:]...)
	return append(dst, key...)
}

type Reader struct {
	f      *os.File
	path   string
	index  []indexEntry
	filter *bloom.Filter
	count  uint64
}

func Open(path string) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if fi.Size() < footerLen {
		f.Close()
		return nil, fmt.Errorf("sstable: file too small to be valid: %s", path)
	}

	var footer [footerLen]byte
	if _, err := f.ReadAt(footer[:], fi.Size()-footerLen); err != nil {
		f.Close()
		return nil, err
	}
	if got := binary.BigEndian.Uint64(footer[32:]); got != magic {
		f.Close()
		return nil, fmt.Errorf("sstable: bad magic 0x%x in %s", got, path)
	}
	indexOff := binary.BigEndian.Uint64(footer[0:])
	indexLen := binary.BigEndian.Uint32(footer[8:])
	bloomOff := binary.BigEndian.Uint64(footer[12:])
	bloomLen := binary.BigEndian.Uint32(footer[20:])
	count := binary.BigEndian.Uint64(footer[24:])

	indexBuf := make([]byte, indexLen)
	if _, err := f.ReadAt(indexBuf, int64(indexOff)); err != nil {
		f.Close()
		return nil, err
	}
	index, err := parseIndex(indexBuf)
	if err != nil {
		f.Close()
		return nil, err
	}

	bloomBuf := make([]byte, bloomLen)
	if _, err := f.ReadAt(bloomBuf, int64(bloomOff)); err != nil {
		f.Close()
		return nil, err
	}
	filter, err := bloom.Unmarshal(bloomBuf)
	if err != nil {
		f.Close()
		return nil, err
	}

	return &Reader{f: f, path: path, index: index, filter: filter, count: count}, nil
}

func parseIndex(b []byte) ([]indexEntry, error) {
	var out []indexEntry
	for len(b) > 0 {
		if len(b) < 4 {
			return nil, fmt.Errorf("sstable: truncated index")
		}
		klen := binary.BigEndian.Uint32(b[:4])
		b = b[4:]
		if uint32(len(b)) < klen+12 {
			return nil, fmt.Errorf("sstable: truncated index entry")
		}
		key := append([]byte(nil), b[:klen]...)
		b = b[klen:]
		off := binary.BigEndian.Uint64(b[:8])
		length := binary.BigEndian.Uint32(b[8:12])
		b = b[12:]
		out = append(out, indexEntry{firstKey: key, offset: off, length: length})
	}
	return out, nil
}

func (r *Reader) Path() string { return r.path }

func (r *Reader) Count() uint64 { return r.count }

func (r *Reader) MayContain(userKey []byte) bool { return r.filter.MayContain(userKey) }

func (r *Reader) Get(userKey []byte, snapshot keys.SeqNum) (value []byte, kind keys.Kind, found bool, err error) {
	if !r.filter.MayContain(userKey) {
		return nil, 0, false, nil
	}
	target := keys.Encode(keys.InternalKey{UserKey: userKey, Seq: snapshot, Kind: keys.KindDelete})
	it := r.NewIterator()
	defer it.Close()
	if err := it.Seek(target); err != nil {
		return nil, 0, false, err
	}
	if !it.Valid() {
		return nil, 0, false, nil
	}
	ik, err := keys.Decode(it.Key())
	if err != nil {
		return nil, 0, false, err
	}
	if !bytesEqual(ik.UserKey, userKey) {
		return nil, 0, false, nil
	}
	return append([]byte(nil), it.Value()...), ik.Kind, true, nil
}

func (r *Reader) Close() error { return r.f.Close() }

type Iterator struct {
	r        *Reader
	blockIdx int
	records  []record
	pos      int
	err      error
}

type record struct {
	key []byte
	val []byte
}

func (r *Reader) NewIterator() *Iterator {
	return &Iterator{r: r, blockIdx: -1, pos: -1}
}

func (it *Iterator) loadBlock(i int) bool {
	if i < 0 || i >= len(it.r.index) {
		it.records = nil
		return false
	}
	e := it.r.index[i]
	buf := make([]byte, e.length)
	if _, err := it.r.f.ReadAt(buf, int64(e.offset)); err != nil {
		it.err = err
		return false
	}
	recs, err := decodeBlock(buf)
	if err != nil {
		it.err = err
		return false
	}
	it.records = recs
	it.blockIdx = i
	return true
}

func decodeBlock(b []byte) ([]record, error) {
	var out []record
	for len(b) > 0 {
		if len(b) < 4 {
			return nil, fmt.Errorf("sstable: truncated record header")
		}
		klen := binary.BigEndian.Uint32(b[:4])
		b = b[4:]
		if uint32(len(b)) < klen {
			return nil, fmt.Errorf("sstable: truncated record key")
		}
		key := b[:klen]
		b = b[klen:]
		if len(b) < 4 {
			return nil, fmt.Errorf("sstable: truncated value header")
		}
		vlen := binary.BigEndian.Uint32(b[:4])
		b = b[4:]
		if uint32(len(b)) < vlen {
			return nil, fmt.Errorf("sstable: truncated value")
		}
		val := b[:vlen]
		b = b[vlen:]
		out = append(out, record{key: key, val: val})
	}
	return out, nil
}

func (it *Iterator) SeekToFirst() {
	it.err = nil
	if len(it.r.index) == 0 {
		it.blockIdx = -1
		it.records = nil
		it.pos = -1
		return
	}
	if it.loadBlock(0) {
		it.pos = 0
	}
}

func (it *Iterator) Seek(target []byte) error {
	it.err = nil

	idx := it.r.index
	lo, hi := 0, len(idx)
	for lo < hi {
		mid := (lo + hi) / 2
		if keys.Compare(idx[mid].firstKey, target) <= 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	start := lo - 1
	if start < 0 {
		start = 0
	}
	for b := start; b < len(idx); b++ {
		if !it.loadBlock(b) {
			return it.err
		}
		for i, rec := range it.records {
			if keys.Compare(rec.key, target) >= 0 {
				it.pos = i
				return nil
			}
		}
	}

	it.records = nil
	it.pos = -1
	it.blockIdx = len(idx)
	return nil
}

func (it *Iterator) Valid() bool {
	return it.err == nil && it.records != nil && it.pos >= 0 && it.pos < len(it.records)
}

func (it *Iterator) Next() bool {
	if it.err != nil {
		return false
	}
	it.pos++
	if it.records != nil && it.pos < len(it.records) {
		return true
	}

	for b := it.blockIdx + 1; b < len(it.r.index); b++ {
		if !it.loadBlock(b) {
			return false
		}
		if len(it.records) > 0 {
			it.pos = 0
			return true
		}
	}
	it.records = nil
	it.pos = -1
	return false
}

func (it *Iterator) Key() []byte { return it.records[it.pos].key }

func (it *Iterator) Value() []byte { return it.records[it.pos].val }

func (it *Iterator) Err() error { return it.err }

func (it *Iterator) Close() error { return nil }

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
