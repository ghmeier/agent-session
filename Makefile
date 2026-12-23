.PHONY: install install-link test

VERSION := $(shell git describe --tags --always --dirty)

install:
	go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(HOME)/.local/bin/agent-session .

install-link:
	cd link && cargo build --release --locked
	install -m 755 link/target/release/agent-session-link $(HOME)/.local/bin/agent-session-link

test:
	go test -race ./...
