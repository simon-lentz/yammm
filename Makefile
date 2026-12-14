# --- Lint & Test ---

.PHONY: lint lint-fix
lint:
	scripts/lint.sh

lint-fix:
	scripts/lint.sh --fix

.PHONY: test
test:
	scripts/test.sh

# The full gate: every pre-commit hook that names no stage, then the manual stage's. pre-commit reads the working
# tree under --all-files, so scripts/stagedtree.sh first refuses one that is not the index.
.PHONY: gate
gate:
	scripts/stagedtree.sh && pre-commit run --all-files --hook-stage manual

# Runs the neo4j package against each server image in Docker. NEO4J_TEST_IMAGES mirrors the matrix in
# .github/workflows/yammm_test.yml: the servers differ, so a green over one image is not evidence that CI passes.
#
# One image only:
#
#   YAMMM_NEO4J_TEST_IMAGE=neo4j:2026.05.0-community make test-integration
ifdef YAMMM_NEO4J_TEST_IMAGE
NEO4J_TEST_IMAGES := $(YAMMM_NEO4J_TEST_IMAGE)
else
NEO4J_TEST_IMAGES ?= neo4j:5.26-enterprise neo4j:2026.05.0-enterprise neo4j:2026.05.0-community
endif

# Every image runs even after one fails. The image comes from the environment at run time, so a cached pass could
# be another image's.
.PHONY: test-integration
test-integration:
	@failed=""; \
	for image in $(NEO4J_TEST_IMAGES); do \
		echo "==> $$image"; \
		YAMMM_NEO4J_TEST_IMAGE=$$image go test -count=1 -tags neo4j_integration \
			-timeout 20m ./neo4j/integration/ || failed="$$failed $$image"; \
	done; \
	if [ -n "$$failed" ]; then echo "integration tests failed on:$$failed"; exit 1; fi

# --- LSP Binary ---

LSP_BINARY = yammm-lsp
LSP_CMD    = ./cmd/yammm-lsp
VERSION   ?= dev
LSP_LDFLAGS = -trimpath -ldflags="-s -w -X main.version=$(VERSION)"

# Shared by the LSP and the CLI.
BIN_DIR = bin

VSCODE_EXT = editors/vscode

GOOS   ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
ifeq ($(GOOS),windows)
  BINARY_EXT = .exe
else
  BINARY_EXT =
endif

.PHONY: build
build:
	go build $(LSP_LDFLAGS) -o $(LSP_BINARY) $(LSP_CMD)

# Into bin/.
.PHONY: build-native
build-native:
	@mkdir -p $(BIN_DIR)/$(GOOS)-$(GOARCH)
	GOOS=$(GOOS) GOARCH=$(GOARCH) go build $(LSP_LDFLAGS) -o $(BIN_DIR)/$(GOOS)-$(GOARCH)/$(LSP_BINARY)$(BINARY_EXT) $(LSP_CMD)

.PHONY: build-all
build-all: build-darwin-arm64 build-darwin-amd64 build-linux-amd64 build-linux-arm64 build-windows-amd64 build-windows-arm64

.PHONY: build-darwin-arm64
build-darwin-arm64:
	@mkdir -p $(BIN_DIR)/darwin-arm64
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build $(LSP_LDFLAGS) -o $(BIN_DIR)/darwin-arm64/$(LSP_BINARY) $(LSP_CMD)

.PHONY: build-darwin-amd64
build-darwin-amd64:
	@mkdir -p $(BIN_DIR)/darwin-amd64
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build $(LSP_LDFLAGS) -o $(BIN_DIR)/darwin-amd64/$(LSP_BINARY) $(LSP_CMD)

.PHONY: build-linux-amd64
build-linux-amd64:
	@mkdir -p $(BIN_DIR)/linux-amd64
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(LSP_LDFLAGS) -o $(BIN_DIR)/linux-amd64/$(LSP_BINARY) $(LSP_CMD)

.PHONY: build-linux-arm64
build-linux-arm64:
	@mkdir -p $(BIN_DIR)/linux-arm64
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(LSP_LDFLAGS) -o $(BIN_DIR)/linux-arm64/$(LSP_BINARY) $(LSP_CMD)

.PHONY: build-windows-amd64
build-windows-amd64:
	@mkdir -p $(BIN_DIR)/windows-amd64
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build $(LSP_LDFLAGS) -o $(BIN_DIR)/windows-amd64/$(LSP_BINARY).exe $(LSP_CMD)

.PHONY: build-windows-arm64
build-windows-arm64:
	@mkdir -p $(BIN_DIR)/windows-arm64
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build $(LSP_LDFLAGS) -o $(BIN_DIR)/windows-arm64/$(LSP_BINARY).exe $(LSP_CMD)

.PHONY: copy-to-vscode
copy-to-vscode:
	rm -rf $(VSCODE_EXT)/bin
	cp -r $(BIN_DIR) $(VSCODE_EXT)/bin

# For development: the native platform only.
.PHONY: build-vscode
build-vscode: build-native copy-to-vscode
	cd $(VSCODE_EXT) && npm ci --no-audit && npm run compile

.PHONY: build-vscode-all
build-vscode-all: build-all copy-to-vscode
	cd $(VSCODE_EXT) && npm ci --no-audit && npm run compile

.PHONY: package-vscode
package-vscode: build-vscode
	cd $(VSCODE_EXT) && npm run package

# --- CLI Binary ---

CLI_BINARY = yammm
CLI_CMD    = ./cmd/yammm
CLI_LDFLAGS = -trimpath -ldflags="-s -w -X main.version=$(VERSION)"

.PHONY: build-cli
build-cli:
	go build $(CLI_LDFLAGS) -o $(CLI_BINARY) $(CLI_CMD)

# Into bin/.
.PHONY: build-cli-native
build-cli-native:
	@mkdir -p $(BIN_DIR)/$(GOOS)-$(GOARCH)
	GOOS=$(GOOS) GOARCH=$(GOARCH) go build $(CLI_LDFLAGS) -o $(BIN_DIR)/$(GOOS)-$(GOARCH)/$(CLI_BINARY)$(BINARY_EXT) $(CLI_CMD)

.PHONY: build-cli-all
build-cli-all: build-cli-darwin-arm64 build-cli-darwin-amd64 build-cli-linux-amd64 build-cli-linux-arm64 build-cli-windows-amd64 build-cli-windows-arm64

.PHONY: build-cli-darwin-arm64
build-cli-darwin-arm64:
	@mkdir -p $(BIN_DIR)/darwin-arm64
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build $(CLI_LDFLAGS) -o $(BIN_DIR)/darwin-arm64/$(CLI_BINARY) $(CLI_CMD)

.PHONY: build-cli-darwin-amd64
build-cli-darwin-amd64:
	@mkdir -p $(BIN_DIR)/darwin-amd64
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build $(CLI_LDFLAGS) -o $(BIN_DIR)/darwin-amd64/$(CLI_BINARY) $(CLI_CMD)

.PHONY: build-cli-linux-amd64
build-cli-linux-amd64:
	@mkdir -p $(BIN_DIR)/linux-amd64
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(CLI_LDFLAGS) -o $(BIN_DIR)/linux-amd64/$(CLI_BINARY) $(CLI_CMD)

.PHONY: build-cli-linux-arm64
build-cli-linux-arm64:
	@mkdir -p $(BIN_DIR)/linux-arm64
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(CLI_LDFLAGS) -o $(BIN_DIR)/linux-arm64/$(CLI_BINARY) $(CLI_CMD)

.PHONY: build-cli-windows-amd64
build-cli-windows-amd64:
	@mkdir -p $(BIN_DIR)/windows-amd64
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build $(CLI_LDFLAGS) -o $(BIN_DIR)/windows-amd64/$(CLI_BINARY).exe $(CLI_CMD)

.PHONY: build-cli-windows-arm64
build-cli-windows-arm64:
	@mkdir -p $(BIN_DIR)/windows-arm64
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build $(CLI_LDFLAGS) -o $(BIN_DIR)/windows-arm64/$(CLI_BINARY).exe $(CLI_CMD)

.PHONY: clean
clean:
	rm -f $(LSP_BINARY) $(CLI_BINARY)
	rm -rf $(BIN_DIR)
	rm -rf $(VSCODE_EXT)/bin
