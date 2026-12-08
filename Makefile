VERSION ?= 0.1.0
LDFLAGS := -s -w -X github.com/FlameMida/agent-hud/internal/adapter/inbound/cli.Version=$(VERSION)
DIST_DIR := dist

.PHONY: build test vet build-all checksums validate-plugins changelog release-dry-run clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/agent-hud ./cmd/agent-hud

test:
	go test -race -shuffle=on -count=1 ./...

vet:
	go vet ./...

build-all:
	mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/agent-hud-darwin-arm64 ./cmd/agent-hud
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/agent-hud-darwin-amd64 ./cmd/agent-hud
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/agent-hud-linux-arm64 ./cmd/agent-hud
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/agent-hud-linux-amd64 ./cmd/agent-hud
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/agent-hud-windows-arm64.exe ./cmd/agent-hud
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/agent-hud-windows-amd64.exe ./cmd/agent-hud

checksums:
	cd $(DIST_DIR) && (command -v sha256sum >/dev/null 2>&1 && sha256sum agent-hud-* || shasum -a 256 agent-hud-*) > checksums.txt

changelog:
	python3 scripts/generate-changelog.py --version "$$(python3 scripts/bump-version.py --bump auto --print-next)"

release-dry-run:
	@NEXT_TAG="$$(python3 scripts/bump-version.py --bump auto --print-next)" && \
	echo "Next release tag: $$NEXT_TAG" && \
	python3 scripts/bump-version.py --verify-sync && \
	python3 scripts/generate-changelog.py --version "$$NEXT_TAG"

validate-plugins:
	claude plugin validate .
	claude plugin validate .claude-plugin/marketplace.json
	agy plugin validate .

clean:
	rm -rf bin $(DIST_DIR)
