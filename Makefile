VERSION := $(shell git describe --tags --always --dirty)

install:
	go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(HOME)/.local/bin/agent-session .

test:
	go test -race ./...
