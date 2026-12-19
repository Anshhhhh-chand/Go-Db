package godb

import "github.com/ronitraj/godb/internal/query"

type QueryResult = query.Result

type kvAdapter struct{ db *DB }

func (a kvAdapter) Get(key []byte) ([]byte, bool, error) { return a.db.Get(key) }
func (a kvAdapter) Put(key, value []byte) error          { return a.db.Put(key, value) }
func (a kvAdapter) Delete(key []byte) error              { return a.db.Delete(key) }
func (a kvAdapter) Scan(start, end []byte) (query.Iterator, error) {
	return a.db.Scan(start, end)
}

func (db *DB) Query(sql string) (*QueryResult, error) {
	return query.Exec(kvAdapter{db}, sql)
}
