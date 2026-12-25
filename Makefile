GOCMD=GO111MODULE=on CGO_ENABLED=0 go
GOBUILD=${GOCMD} build

.PHONY: init
# Install repository hooks with the existing toolchain
init:
	python3 -B tools/quality.py install

.PHONY: install-generators
# Download and install optional code generation tools
install-generators:
	go install github.com/google/wire/cmd/wire@latest
	go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
	go install github.com/envoyproxy/protoc-gen-validate@latest
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
	go install github.com/google/gnostic/cmd/protoc-gen-openapi@latest

.PHONY: test
# Run tests
test:
	go test -race -cover ./...

.PHONY: vet
# Run go vet
vet:
	go vet ./...

.PHONY: lint
# Run lint
lint:
	golangci-lint run ./...

.PHONY: license-check
license-check: export GOPROXY := off
license-check: export GONOPROXY := none
license-check: export GOTOOLCHAIN := local
# Check dependency licenses using the local module cache
license-check:
	python3 -B tools/quality.py licenses

.PHONY: license-report
# Generate local license reports
license-report:
	./.hack/licenses-generate

.PHONY: test-coverage
# Run tests with coverage
test-coverage:
	./.hack/tools.sh test_coverage

# Show help
help:
	@echo ''
	@echo 'Usage:'
	@echo ' make [target]'
	@echo ''
	@echo 'Targets:'
	@awk '/^[a-zA-Z\-\_0-9]+:/ { \
	helpMessage = match(lastLine, /^# (.*)/); \
		if (helpMessage) { \
			helpCommand = substr($$1, 0, index($$1, ":")-1); \
			helpMessage = substr(lastLine, RSTART + 2, RLENGTH); \
			printf "\033[36m%-22s\033[0m %s\n", helpCommand,helpMessage; \
		} \
	} \
	{ lastLine = $$0 }' $(MAKEFILE_LIST)

.DEFAULT_GOAL := help
