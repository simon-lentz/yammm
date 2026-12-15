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
#   YAMMM_NEO4J_TEST_IMAGE=neo4j:2026.10.2-community make test-integration
ifdef YAMMM_NEO4J_TEST_IMAGE
NEO4J_TEST_IMAGES := $(YAMMM_NEO4J_TEST_IMAGE)
else
NEO4J_TEST_IMAGES ?= neo4j:5.26-enterprise neo4j:2026.10.2-enterprise neo4j:2026.10.2-community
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

# --- Binary ---

BINARY   = yammm
CMD      = ./cmd/yammm
VERSION ?= dev
LDFLAGS  = -trimpath -ldflags="-s -w -X main.version=$(VERSION)"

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
	go build $(LDFLAGS) -o $(BINARY) $(CMD)

# Into bin/.
.PHONY: build-native
build-native:
	@mkdir -p $(BIN_DIR)/$(GOOS)-$(GOARCH)
	GOOS=$(GOOS) GOARCH=$(GOARCH) go build $(LDFLAGS) -o $(BIN_DIR)/$(GOOS)-$(GOARCH)/$(BINARY)$(BINARY_EXT) $(CMD)

.PHONY: build-all
build-all: build-darwin-arm64 build-darwin-amd64 build-linux-amd64 build-linux-arm64 build-windows-amd64 build-windows-arm64

.PHONY: build-darwin-arm64
build-darwin-arm64:
	@mkdir -p $(BIN_DIR)/darwin-arm64
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build $(LDFLAGS) -o $(BIN_DIR)/darwin-arm64/$(BINARY) $(CMD)

.PHONY: build-darwin-amd64
build-darwin-amd64:
	@mkdir -p $(BIN_DIR)/darwin-amd64
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build $(LDFLAGS) -o $(BIN_DIR)/darwin-amd64/$(BINARY) $(CMD)

.PHONY: build-linux-amd64
build-linux-amd64:
	@mkdir -p $(BIN_DIR)/linux-amd64
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o $(BIN_DIR)/linux-amd64/$(BINARY) $(CMD)

.PHONY: build-linux-arm64
build-linux-arm64:
	@mkdir -p $(BIN_DIR)/linux-arm64
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(LDFLAGS) -o $(BIN_DIR)/linux-arm64/$(BINARY) $(CMD)

.PHONY: build-windows-amd64
build-windows-amd64:
	@mkdir -p $(BIN_DIR)/windows-amd64
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build $(LDFLAGS) -o $(BIN_DIR)/windows-amd64/$(BINARY).exe $(CMD)

.PHONY: build-windows-arm64
build-windows-arm64:
	@mkdir -p $(BIN_DIR)/windows-arm64
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build $(LDFLAGS) -o $(BIN_DIR)/windows-arm64/$(BINARY).exe $(CMD)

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

.PHONY: clean
clean:
	rm -f $(BINARY)
	rm -rf $(BIN_DIR)
	rm -rf $(VSCODE_EXT)/bin
