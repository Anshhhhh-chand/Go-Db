package memtable

import (
	"bytes"
	"math/rand"

	"github.com/ronitraj/godb/internal/keys"
)

const (
	maxLevel    = 16
	probability = 0.25
)

type node struct {
	key   []byte
	value []byte
	next  []*node
}

type Memtable struct {
	head   *node
	level  int
	rng    *rand.Rand
	length int
	bytes  int
}

func New() *Memtable {
	return &Memtable{
		head:  &node{next: make([]*node, maxLevel)},
		level: 1,
		rng:   rand.New(rand.NewSource(0x1E3779B97F4A7C15)),
	}
}

func (m *Memtable) Len() int { return m.length }

func (m *Memtable) Size() int { return m.bytes }

func (m *Memtable) randomLevel() int {
	lvl := 1
	for lvl < maxLevel && m.rng.Float64() < probability {
		lvl++
	}
	return lvl
}

func (m *Memtable) Put(ik keys.InternalKey, value []byte) {
	encoded := keys.Encode(ik)

	var update [maxLevel]*node
	x := m.head
	for i := m.level - 1; i >= 0; i-- {
		for x.next[i] != nil && keys.Compare(x.next[i].key, encoded) < 0 {
			x = x.next[i]
		}
		update[i] = x
	}

	lvl := m.randomLevel()
	if lvl > m.level {
		for i := m.level; i < lvl; i++ {
			update[i] = m.head
		}
		m.level = lvl
	}

	n := &node{key: encoded, value: value, next: make([]*node, lvl)}
	for i := 0; i < lvl; i++ {
		n.next[i] = update[i].next[i]
		update[i].next[i] = n
	}
	m.length++
	m.bytes += len(encoded) + len(value)
}

func (m *Memtable) Get(userKey []byte, snapshot keys.SeqNum) (value []byte, kind keys.Kind, found bool) {

	target := keys.Encode(keys.InternalKey{UserKey: userKey, Seq: snapshot, Kind: keys.KindDelete})

	x := m.head
	for i := m.level - 1; i >= 0; i-- {
		for x.next[i] != nil && keys.Compare(x.next[i].key, target) < 0 {
			x = x.next[i]
		}
	}
	cand := x.next[0]
	if cand == nil {
		return nil, 0, false
	}
	ik, err := keys.Decode(cand.key)
	if err != nil || !equal(ik.UserKey, userKey) {
		return nil, 0, false
	}
	return cand.value, ik.Kind, true
}

type Iterator struct {
	cur *node
	end []byte
}

func (m *Memtable) NewIterator(start, end []byte) *Iterator {
	x := m.head
	if start != nil {
		target := keys.Encode(keys.InternalKey{UserKey: start, Seq: keys.SeqNum(^uint64(0)), Kind: keys.KindSet})
		for i := m.level - 1; i >= 0; i-- {
			for x.next[i] != nil && keys.Compare(x.next[i].key, target) < 0 {
				x = x.next[i]
			}
		}
	}
	return &Iterator{cur: x, end: end}
}

func (it *Iterator) Next() bool {
	if it.cur == nil {
		return false
	}
	it.cur = it.cur.next[0]
	if it.cur == nil {
		return false
	}
	if it.end != nil && bytes.Compare(keys.UserKey(it.cur.key), it.end) >= 0 {
		it.cur = nil
		return false
	}
	return true
}

func (it *Iterator) Key() []byte { return it.cur.key }

func (it *Iterator) Value() []byte { return it.cur.value }

func equal(a, b []byte) bool {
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
