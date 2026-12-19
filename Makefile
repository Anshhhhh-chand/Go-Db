.PHONY: all build test race bench vet cover server cli clean

all: vet test

build:
	go build ./...

test:
	go test ./...

race:
	go test -race ./...

bench:
	go test -run '^$$' -bench=. -benchmem ./...
	go run ./cmd/godb-bench -n 200000

vet:
	go vet ./...

cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

server:
	go run ./cmd/godb-server -addr :6380 -dir ./data

cli:
	go run ./cmd/godb-cli -addr 127.0.0.1:6380

clean:
	rm -rf ./data coverage.out
	go clean ./...
