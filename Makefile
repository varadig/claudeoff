GO      ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/varadig/claudeoff/internal/version.Version=$(VERSION)
BUILD   := CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)"

# os/arch[/arm] triples for the dist target
CLI_TARGETS    := darwin/arm64 darwin/amd64 windows/amd64 linux/amd64 linux/arm64
SERVER_TARGETS := linux/arm64 linux/arm/7 linux/amd64

.PHONY: build test lint dist clean

build:
	$(BUILD) -o bin/ ./cmd/...

test:
	$(GO) test ./...

lint:
	$(GO) vet ./...
	@if command -v staticcheck >/dev/null 2>&1; then staticcheck ./...; \
	else echo "staticcheck is not installed, skipping (go install honnef.co/go/tools/cmd/staticcheck@latest)"; fi

dist: clean
	@set -e; for t in $(CLI_TARGETS); do \
		os=$${t%%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
		echo "claudeoff  $$os/$$arch"; \
		GOOS=$$os GOARCH=$$arch $(BUILD) -o dist/claudeoff-$$os-$$arch$$ext ./cmd/claudeoff; \
	done
	@set -e; for t in $(SERVER_TARGETS); do \
		os=$$(echo $$t | cut -d/ -f1); arch=$$(echo $$t | cut -d/ -f2); arm=$$(echo $$t | cut -s -d/ -f3); \
		name=claudeoffd-$$os-$$arch$${arm:+v$$arm}; echo "claudeoffd $$os/$$arch$${arm:+v$$arm}"; \
		GOOS=$$os GOARCH=$$arch GOARM=$$arm $(BUILD) -o dist/$$name ./cmd/claudeoffd; \
	done

clean:
	rm -rf bin dist
