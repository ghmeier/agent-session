.PHONY: install install-link test

VERSION := $(shell git describe --tags --always --dirty)

install:
	go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(HOME)/.local/bin/ase ./cmd/ase

install-link:
	cd link && cargo build --release --locked
	install -m 755 link/target/release/ase-link $(HOME)/.local/bin/ase-link

test:
	go test -race ./...
