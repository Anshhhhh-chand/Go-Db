package godb

import (
	"github.com/ronitraj/godb/internal/keys"
	"github.com/ronitraj/godb/internal/lsm"
	"github.com/ronitraj/godb/internal/txn"
)

type Options struct {
	Dir string

	MemtableThreshold int

	L0CompactionTrigger int

	SyncWrites bool
}

type DB struct {
	e     *lsm.Engine
	store *txn.Store
}

type Iterator = lsm.ScanIterator

type Tx = txn.Txn

type TxIterator = txn.ScanIterator

var ErrConflict = txn.ErrConflict

func Open(dir string) (*DB, error) {
	return OpenWith(Options{Dir: dir, SyncWrites: true})
}

func OpenWith(opts Options) (*DB, error) {
	e, err := lsm.Open(lsm.Options{
		Dir:                 opts.Dir,
		MemtableThreshold:   opts.MemtableThreshold,
		L0CompactionTrigger: opts.L0CompactionTrigger,
		SyncWrites:          opts.SyncWrites,
	})
	if err != nil {
		return nil, err
	}
	return &DB{e: e, store: txn.New(e)}, nil
}

func (db *DB) Put(key, value []byte) error {
	_, err := db.e.Commit(lsm.NoSnapshot, []lsm.Mutation{{Key: key, Value: value, Kind: keys.KindSet}})
	return err
}

func (db *DB) Delete(key []byte) error {
	_, err := db.e.Commit(lsm.NoSnapshot, []lsm.Mutation{{Key: key, Kind: keys.KindDelete}})
	return err
}

func (db *DB) Get(key []byte) (value []byte, found bool, err error) {
	return db.e.Get(key, db.e.CurrentSeq())
}

func (db *DB) Scan(start, end []byte) (*Iterator, error) {
	return db.e.Scan(start, end), nil
}

func (db *DB) Begin() *Tx { return db.store.Begin() }

func (db *DB) Close() error { return db.e.Close() }
