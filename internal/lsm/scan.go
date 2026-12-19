package lsm

import (
	"bytes"
	"container/heap"

	"github.com/ronitraj/godb/internal/keys"
	"github.com/ronitraj/godb/internal/memtable"
	"github.com/ronitraj/godb/internal/sstable"
)

func seekTarget(userKey []byte) []byte {
	return keys.Encode(keys.InternalKey{UserKey: userKey, Seq: keys.SeqNum(^uint64(0)), Kind: keys.KindDelete})
}

type srcIter interface {
	valid() bool
	key() []byte
	value() []byte
	next()
}

type memEntry struct{ k, v []byte }

type sliceIter struct {
	entries []memEntry
	i       int
}

func (s *sliceIter) valid() bool   { return s.i < len(s.entries) }
func (s *sliceIter) key() []byte   { return s.entries[s.i].k }
func (s *sliceIter) value() []byte { return s.entries[s.i].v }
func (s *sliceIter) next()         { s.i++ }

type memIterAdapter struct {
	it *memtable.Iterator
	ok bool
}

func newMemIterAdapter(m *memtable.Memtable, start, end []byte) *memIterAdapter {
	it := m.NewIterator(start, end)
	a := &memIterAdapter{it: it}
	a.ok = it.Next()
	return a
}

func (a *memIterAdapter) valid() bool   { return a.ok }
func (a *memIterAdapter) key() []byte   { return a.it.Key() }
func (a *memIterAdapter) value() []byte { return a.it.Value() }
func (a *memIterAdapter) next()         { a.ok = a.it.Next() }

type sstIterAdapter struct {
	it  *sstable.Iterator
	end []byte
}

func newSSTIterAdapter(r *sstable.Reader, start, end []byte) *sstIterAdapter {
	it := r.NewIterator()
	if start != nil {
		it.Seek(seekTarget(start))
	} else {
		it.SeekToFirst()
	}
	return &sstIterAdapter{it: it, end: end}
}

func (a *sstIterAdapter) valid() bool {
	if !a.it.Valid() {
		return false
	}
	if a.end != nil && bytes.Compare(keys.UserKey(a.it.Key()), a.end) >= 0 {
		return false
	}
	return true
}
func (a *sstIterAdapter) key() []byte   { return a.it.Key() }
func (a *sstIterAdapter) value() []byte { return a.it.Value() }
func (a *sstIterAdapter) next()         { a.it.Next() }

type srcHeap []srcIter

func (h srcHeap) Len() int           { return len(h) }
func (h srcHeap) Less(i, j int) bool { return keys.Compare(h[i].key(), h[j].key()) < 0 }
func (h srcHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *srcHeap) Push(x any)        { *h = append(*h, x.(srcIter)) }
func (h *srcHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

type ScanIterator struct {
	e            *Engine
	snapshot     keys.SeqNum
	ownsSnapshot bool
	pinned       []*tableHandle
	h            srcHeap
	decided      []byte
	curKey       []byte
	curVal       []byte
	closed       bool
}

func (e *Engine) Scan(start, end []byte) *ScanIterator {
	snapshot := e.AcquireSnapshot()
	it := e.ScanSnapshot(snapshot, start, end)
	it.ownsSnapshot = true
	return it
}

func (e *Engine) ScanSnapshot(snapshot keys.SeqNum, start, end []byte) *ScanIterator {
	e.mu.RLock()

	var entries []memEntry
	mit := e.mem.NewIterator(start, end)
	for mit.Next() {
		entries = append(entries,
			memEntry{k: append([]byte(nil), mit.Key()...), v: append([]byte(nil), mit.Value()...)})
	}
	imms := make([]*memtable.Memtable, len(e.imm))
	for i, im := range e.imm {
		imms[i] = im.mem
	}
	pinned := make([]*tableHandle, 0, len(e.tables))
	for _, t := range e.tables {
		t.acquire()
		pinned = append(pinned, t)
	}
	e.mu.RUnlock()

	var srcs []srcIter
	srcs = append(srcs, &sliceIter{entries: entries})
	for _, m := range imms {
		srcs = append(srcs, newMemIterAdapter(m, start, end))
	}
	for _, t := range pinned {
		srcs = append(srcs, newSSTIterAdapter(t.reader, start, end))
	}

	h := make(srcHeap, 0, len(srcs))
	for _, s := range srcs {
		if s.valid() {
			h = append(h, s)
		}
	}
	heap.Init(&h)

	return &ScanIterator{e: e, snapshot: snapshot, pinned: pinned, h: h}
}

func (s *ScanIterator) Snapshot() keys.SeqNum { return s.snapshot }

func (s *ScanIterator) advanceTop() {
	s.h[0].next()
	if s.h[0].valid() {
		heap.Fix(&s.h, 0)
	} else {
		heap.Pop(&s.h)
	}
}

func (s *ScanIterator) Next() bool {
	for len(s.h) > 0 {
		ik, err := keys.Decode(s.h[0].key())
		if err != nil {
			s.advanceTop()
			continue
		}
		uk := ik.UserKey
		if s.decided != nil && bytes.Equal(uk, s.decided) {
			s.advanceTop()
			continue
		}
		s.decided = append([]byte(nil), uk...)

		var chosenVal []byte
		var chosenKind keys.Kind
		chosen := false
		for len(s.h) > 0 {
			jk, jerr := keys.Decode(s.h[0].key())
			if jerr != nil || !bytes.Equal(jk.UserKey, uk) {
				break
			}
			if !chosen && jk.Seq <= s.snapshot {
				chosenVal = append([]byte(nil), s.h[0].value()...)
				chosenKind = jk.Kind
				chosen = true
			}
			s.advanceTop()
		}
		if chosen && chosenKind != keys.KindDelete {
			s.curKey = s.decided
			s.curVal = chosenVal
			return true
		}
	}
	return false
}

func (s *ScanIterator) Key() []byte { return s.curKey }

func (s *ScanIterator) Value() []byte { return s.curVal }

func (s *ScanIterator) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	for _, t := range s.pinned {
		t.release()
	}
	if s.ownsSnapshot {
		s.e.ReleaseSnapshot(s.snapshot)
	}
	return nil
}
