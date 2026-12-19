# GoDB

GoDB is a persistent key-value database written in Go using only the standard library. It implements an LSM-tree-based storage engine with write-ahead logging, transaction support, Bloom filters, background compaction, and a basic SQL query interface.

The project explores database internals, particularly data storage, indexing, concurrent transactions, and crash recovery.

## Features

- **Storage Engine:** LSM-tree architecture with a skip-list memtable and immutable on-disk SSTables.
- **Persistence:** Write-ahead logging with checksums and recovery support.
- **Transactions:** MVCC-based snapshot isolation with optimistic write conflict detection.
- **Indexing:** Per-SSTable Bloom filters and sparse block indexes for efficient lookups.
- **Compaction:** Background merging of SSTables to manage obsolete records and storage usage.
- **SQL Interface:** Basic SQL operations with primary and secondary indexes.
- **Networking:** TCP server with a custom length-prefixed protocol and interactive CLI.
- **Zero External Dependencies:** Implemented using the Go standard library.

## Architecture

```
              Client / CLI
                   |
              TCP Protocol
                   |
              TCP Server
                   |
              Query Layer
         (Parser and Executor)
                   |
           Transaction Manager
                 (MVCC)
                   |
             Storage Engine
          /        |        \
      MemTable    WAL     SSTables
                            |
                        Compaction
                            |
                           Disk
```

The storage engine uses versioned internal keys to maintain multiple versions of a record. Sequence numbers determine record ordering and visibility within transaction snapshots.

Writes are recorded in the write-ahead log and stored in an in-memory memtable. When the memtable reaches its configured threshold, its contents are flushed to an immutable SSTable on disk.

Bloom filters and sparse indexes help reduce unnecessary reads, while background compaction merges SSTables and removes obsolete versions where applicable.

## Getting Started

### Prerequisites

- Go 1.22 or later
- Make (optional)
- Docker (optional)

### Start the Server

```bash
make server
```

Alternatively:

```bash
go run ./cmd/godb-server -addr :6380 -dir ./data
```

### Start the CLI

```bash
make cli
```

## Usage

### Key-Value Operations

```
godb> PUT hello world
OK

godb> GET hello
world
```

Supported commands:

- `GET`
- `PUT`
- `DEL`
- `SCAN`

### SQL Operations

```sql
CREATE TABLE users (
    id INT,
    name TEXT,
    city TEXT,
    PRIMARY KEY (id)
);

INSERT INTO users (id, name, city)
VALUES (1, 'alice', 'paris');

CREATE INDEX ON users (city);

SELECT name FROM users WHERE city = 'paris';
```

Supported SQL operations:

- `CREATE TABLE`
- `CREATE INDEX`
- `INSERT`
- `SELECT ... WHERE`
- `UPDATE`
- `DELETE`

The SQL layer translates supported operations into key-value operations handled by the storage engine.

## Library Usage

GoDB can also be used as an embedded database within a Go application.

### Basic Operations

```go
db, err := godb.Open("./data")
if err != nil {
    log.Fatal(err)
}
defer db.Close()

db.Put([]byte("name"), []byte("godb"))

value, found, err := db.Get([]byte("name"))
if err == nil && found {
    fmt.Println(string(value))
}
```

### Range Scans

```go
it, err := db.Scan([]byte("a"), []byte("z"))
if err != nil {
    log.Fatal(err)
}
defer it.Close()

for it.Next() {
    fmt.Printf("%s = %s\n", it.Key(), it.Value())
}
```

### Transactions

```go
tx := db.Begin()

tx.Put([]byte("key"), []byte("value"))

if err := tx.Commit(); err != nil {
    log.Println(err)
}
```

Transactions use snapshot isolation with optimistic conflict detection to handle concurrent writes.

## Storage Engine

### Write Path

```
Write Request
      |
Write-Ahead Log
      |
   MemTable
      |
 Flush to Disk
      |
   SSTable
      |
  Compaction
```

The write-ahead log provides recovery support for writes that have not yet been flushed to disk. The memtable uses a skip list to maintain records in sorted order.

### Read Path

```
Read Request
      |
   MemTable
      |
   SSTables
      |
 Bloom Filter
      |
 Sparse Index
      |
  Data Block
```

Reads first check the in-memory data structures before searching relevant SSTables. Bloom filters help reduce unnecessary data-block reads.

## Docker

```bash
docker build -t godb .
docker run -p 6380:6380 -v godb-data:/data godb
```

## Testing

```bash
make race
make bench
make cover
```

- Unit tests for individual packages.
- Randomized operations compared against an in-memory reference map.
- Crash-recovery tests using forced process termination.
- Concurrent execution tests using the Go race detector.
- Throughput and latency benchmarks.

## Benchmarks

Local benchmark results on Apple Silicon using an in-memory temporary directory with synchronous writes disabled.

| Operation | Throughput | P50 Latency | P99 Latency |
|---|---:|---:|---:|
| Write | ~790K ops/sec | 0.6 µs | 7.8 µs |
| Read (hit) | ~284K ops/sec | 2.5 µs | 16 µs |
| Read (miss) | ~4.5M ops/sec | 83 ns | 1.6 µs |

Missing-key lookups benefit from Bloom filters, which can avoid unnecessary SSTable data-block reads.

Performance depends on hardware, dataset size, workload characteristics, and durability settings. These results do not represent synchronous disk-write performance.

## Project Structure

```
godb/
├── godb.go
├── godb_query.go
├── internal/
│   ├── keys/
│   ├── memtable/
│   ├── wal/
│   ├── sstable/
│   ├── bloom/
│   ├── lsm/
│   ├── txn/
│   ├── query/
│   ├── protocol/
│   └── crashtest/
└── cmd/
    ├── godb-server/
    ├── godb-cli/
    └── godb-bench/
```

## Current Limitations

- Limited SQL support.
- Snapshot isolation rather than full serializable isolation.
- Single-node architecture without distributed replication or sharding.
- Not validated for production workloads.

## Future Improvements

- Block caching and memory management.
- Advanced compaction strategies.
- Extended SQL query support.
- Performance testing with larger, disk-backed datasets.
- Server authentication and access control.

