PREFIX ?= $(HOME)/.local
SKILLS ?= $(HOME)/.claude/skills

# Go's downloads stay in this folder instead of ~/go.
export GOPATH := $(CURDIR)/.gopath
export GOFLAGS := -modcacherw

.PHONY: build test install uninstall

build:
	go build -o progrex ./cmd/progrex

test:
	go test ./...

# Installs the binary and links the agent skill so agents pick it up.
install:
	go build -o $(PREFIX)/bin/progrex ./cmd/progrex
	mkdir -p $(SKILLS)
	ln -sfn $(CURDIR)/skills/progrex $(SKILLS)/progrex

uninstall:
	rm -f $(PREFIX)/bin/progrex
	rm -f $(SKILLS)/progrex
