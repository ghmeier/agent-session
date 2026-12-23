.PHONY: install install-link test release

VERSION := $(shell git describe --tags --always --dirty)

install:
	go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(HOME)/.local/bin/ase ./cmd/ase

install-link:
	cd link && cargo build --release --locked
	install -m 755 link/target/release/ase-link $(HOME)/.local/bin/ase-link

test:
	go test -race ./...

release:
	scripts/build-connector.sh
	GITHUB_TOKEN="$$(gh auth token)" HOMEBREW_TAP_TOKEN="$$(gh auth token)" goreleaser release --clean
