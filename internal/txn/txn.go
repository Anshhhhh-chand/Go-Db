package txn

import (
	"errors"
	"sort"

	"github.com/ronitraj/godb/internal/keys"
	"github.com/ronitraj/godb/internal/lsm"
)

var ErrConflict = lsm.ErrConflict

var ErrDone = errors.New("txn: transaction already finished")

type Store struct {
	e *lsm.Engine
}

func New(e *lsm.Engine) *Store { return &Store{e: e} }

func (s *Store) Engine() *lsm.Engine { return s.e }

type writeOp struct {
	value []byte
	kind  keys.Kind
}

type Txn struct {
	store   *Store
	readSeq keys.SeqNum
	writes  map[string]writeOp
	done    bool
}

func (s *Store) Begin() *Txn {
	return &Txn{
		store:   s,
		readSeq: s.e.AcquireSnapshot(),
		writes:  make(map[string]writeOp),
	}
}

func (t *Txn) Get(key []byte) ([]byte, bool, error) {
	if t.done {
		return nil, false, ErrDone
	}
	if w, ok := t.writes[string(key)]; ok {
		if w.kind == keys.KindDelete {
			return nil, false, nil
		}
		return append([]byte(nil), w.value...), true, nil
	}
	return t.store.e.Get(key, t.readSeq)
}

func (t *Txn) Put(key, value []byte) error {
	if t.done {
		return ErrDone
	}
	t.writes[string(key)] = writeOp{value: append([]byte(nil), value...), kind: keys.KindSet}
	return nil
}

func (t *Txn) Delete(key []byte) error {
	if t.done {
		return ErrDone
	}
	t.writes[string(key)] = writeOp{kind: keys.KindDelete}
	return nil
}

func (t *Txn) Commit() error {
	if t.done {
		return ErrDone
	}
	defer t.finish()

	if len(t.writes) == 0 {
		return nil
	}
	batch := make([]lsm.Mutation, 0, len(t.writes))
	for k, w := range t.writes {
		batch = append(batch, lsm.Mutation{Key: []byte(k), Value: w.value, Kind: w.kind})
	}
	_, err := t.store.e.Commit(t.readSeq, batch)
	return err
}

func (t *Txn) Rollback() error {
	if t.done {
		return ErrDone
	}
	t.finish()
	return nil
}

func (t *Txn) finish() {
	t.done = true
	t.store.e.ReleaseSnapshot(t.readSeq)
	t.writes = nil
}

func (t *Txn) Scan(start, end []byte) (*ScanIterator, error) {
	if t.done {
		return nil, ErrDone
	}

	var buffered []bufEntry
	for k, w := range t.writes {
		if inRange([]byte(k), start, end) {
			buffered = append(buffered, bufEntry{key: []byte(k), op: w})
		}
	}
	sort.Slice(buffered, func(i, j int) bool { return string(buffered[i].key) < string(buffered[j].key) })

	base := t.store.e.ScanSnapshot(t.readSeq, start, end)
	return &ScanIterator{base: base, buffered: buffered}, nil
}

func inRange(k, start, end []byte) bool {
	if start != nil && string(k) < string(start) {
		return false
	}
	if end != nil && string(k) >= string(end) {
		return false
	}
	return true
}

type bufEntry struct {
	key []byte
	op  writeOp
}

type ScanIterator struct {
	base     *lsm.ScanIterator
	buffered []bufEntry
	bi       int

	baseValid bool
	baseKey   []byte
	baseVal   []byte

	curKey  []byte
	curVal  []byte
	started bool
}

func (s *ScanIterator) advanceBase() {
	s.baseValid = s.base.Next()
	if s.baseValid {
		s.baseKey = s.base.Key()
		s.baseVal = s.base.Value()
	}
}

func (s *ScanIterator) Next() bool {
	if !s.started {
		s.started = true
		s.advanceBase()
	}
	for {
		var bufKey []byte
		if s.bi < len(s.buffered) {
			bufKey = s.buffered[s.bi].key
		}

		switch {
		case !s.baseValid && bufKey == nil:
			return false

		case bufKey == nil || (s.baseValid && string(s.baseKey) < string(bufKey)):

			s.curKey = append([]byte(nil), s.baseKey...)
			s.curVal = append([]byte(nil), s.baseVal...)
			s.advanceBase()
			return true

		case !s.baseValid || string(bufKey) < string(s.baseKey):

			e := s.buffered[s.bi]
			s.bi++
			if e.op.kind == keys.KindDelete {
				continue
			}
			s.curKey = append([]byte(nil), e.key...)
			s.curVal = append([]byte(nil), e.op.value...)
			return true

		default:

			e := s.buffered[s.bi]
			s.bi++
			s.advanceBase()
			if e.op.kind == keys.KindDelete {
				continue
			}
			s.curKey = append([]byte(nil), e.key...)
			s.curVal = append([]byte(nil), e.op.value...)
			return true
		}
	}
}

func (s *ScanIterator) Key() []byte { return s.curKey }

func (s *ScanIterator) Value() []byte { return s.curVal }

func (s *ScanIterator) Close() error { return s.base.Close() }
