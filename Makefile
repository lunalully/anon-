SHELL := /bin/bash
VERSION ?= 1.0.0
BIN := bin/anon
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all build install test race vet fmt check smoke bench clean

all: check build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/anon

install:
	CGO_ENABLED=0 go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/anon

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal pkg data tests

check: fmt vet test

smoke: build
	./scripts/smoke_test.sh $(BIN)

bench:
	go test -bench=. -benchmem -run='^$$' ./internal/modules/correlation/

clean:
	rm -rf bin dist coverage.out
