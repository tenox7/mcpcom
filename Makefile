BIN ?= $(shell go env GOPATH)/bin/mcpcom

.PHONY: build test install

build:
	go build -o mcpcom .

test:
	go test -race ./...

install:
	rm -f $(BIN)
	go build -o $(BIN) .
