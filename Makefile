# Croncrow build. Needs Go (see go.mod) and Node.js + npm for the UI.
#   make build        UI + server + agent into bin/
#   make agents       release agent binaries for every architecture
#   make clis         the command-line client for every platform
#   make packages     .deb and .rpm of the agent (nfpm, through Docker)
#   make test lint e2e

GO       ?= go
NPM      ?= npm
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || echo dev)
LDFLAGS  := -s -w -X github.com/achedon12/croncrow/internal/version.Version=$(VERSION)
GOBUILD  := CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)"

.PHONY: all ui build server agent cli clis agents packages test-packages test test-go test-ui lint lint-go lint-ui e2e clean

all: build

ui:
	cd web && $(NPM) ci && $(NPM) run build
	@touch web/dist/.gitkeep

build: ui server agent

server:
	$(GOBUILD) -o bin/croncrow ./cmd/croncrow

agent:
	$(GOBUILD) -o bin/croncrow-agent ./cmd/croncrow-agent

cli:
	$(GOBUILD) -o bin/croncrow-cli ./cmd/croncrow-cli

# The command-line client for every platform of the release.
clis:
	GOOS=linux GOARCH=amd64 $(GOBUILD) -o bin/croncrow-cli-linux-amd64 ./cmd/croncrow-cli
	GOOS=linux GOARCH=arm64 $(GOBUILD) -o bin/croncrow-cli-linux-arm64 ./cmd/croncrow-cli
	GOOS=darwin GOARCH=arm64 $(GOBUILD) -o bin/croncrow-cli-darwin-arm64 ./cmd/croncrow-cli
	GOOS=darwin GOARCH=amd64 $(GOBUILD) -o bin/croncrow-cli-darwin-amd64 ./cmd/croncrow-cli
	GOOS=windows GOARCH=amd64 $(GOBUILD) -o bin/croncrow-cli-windows-amd64.exe ./cmd/croncrow-cli

# Release assets downloaded by scripts/install.sh.
agents:
	GOOS=linux GOARCH=amd64 $(GOBUILD) -o bin/croncrow-agent-linux-amd64 ./cmd/croncrow-agent
	GOOS=linux GOARCH=arm64 $(GOBUILD) -o bin/croncrow-agent-linux-arm64 ./cmd/croncrow-agent
	GOOS=linux GOARCH=arm GOARM=7 $(GOBUILD) -o bin/croncrow-agent-linux-armv7 ./cmd/croncrow-agent
	GOOS=windows GOARCH=amd64 $(GOBUILD) -o bin/croncrow-agent-windows-amd64.exe ./cmd/croncrow-agent
	GOOS=darwin GOARCH=arm64 $(GOBUILD) -o bin/croncrow-agent-darwin-arm64 ./cmd/croncrow-agent
	GOOS=darwin GOARCH=amd64 $(GOBUILD) -o bin/croncrow-agent-darwin-amd64 ./cmd/croncrow-agent
	GOOS=freebsd GOARCH=amd64 $(GOBUILD) -o bin/croncrow-agent-freebsd-amd64 ./cmd/croncrow-agent
	cd bin && sha256sum croncrow-agent-linux-* croncrow-agent-windows-amd64.exe croncrow-agent-darwin-* croncrow-agent-freebsd-* > checksums.txt

# The agent's .deb and .rpm for every architecture, into bin/packages/.
# VERSION must look like X.Y.Z (git describe gives that from a tag).
packages: agents
	sh packaging/build.sh bin bin/packages $(VERSION)

# Builds two versions of the amd64 packages and installs, upgrades and
# removes them in Debian, Ubuntu and Rocky Linux containers (Docker).
test-packages:
	rm -rf bin/test-packages
	for v in 0.0.1 0.0.2; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath \
			-ldflags "-s -w -X github.com/achedon12/croncrow/internal/version.Version=$$v" \
			-o bin/test-packages/$$v/croncrow-agent-linux-amd64 ./cmd/croncrow-agent && \
		ARCHES=amd64 sh packaging/build.sh bin/test-packages/$$v bin/test-packages/$$v $$v || exit 1; \
	done
	sh scripts/test-packages.sh bin/test-packages/0.0.1 bin/test-packages/0.0.2

test: test-go test-ui

test-go:
	$(GO) test ./...

test-ui:
	cd web && $(NPM) test

lint: lint-go lint-ui

lint-go:
	$(GO) vet ./...
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

lint-ui:
	cd web && $(NPM) run lint && $(NPM) run typecheck

# End-to-end tests against the built server (one worker).
e2e: build
	cd web && $(NPM) run test:e2e -- --workers=1

clean:
	rm -rf bin web/dist/assets web/dist/index.html
