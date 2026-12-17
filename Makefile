APP=maintenance-reminder
MAIN=./cmd/maintenance-reminder
VERSION ?= dev
LDFLAGS ?= -s -w -X main.version=$(VERSION)
RELEASE_TARGETS=linux-amd64 linux-arm64 darwin-amd64 darwin-arm64

.PHONY: test vet build release clean-release build-linux-amd64 build-linux-arm64 build-darwin-amd64 build-darwin-arm64

test:
	go test ./...

vet:
	go vet ./...

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(APP) $(MAIN)

build-linux-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(APP)-linux-amd64 $(MAIN)

build-linux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(APP)-linux-arm64 $(MAIN)

build-darwin-amd64:
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(APP)-darwin-amd64 $(MAIN)

build-darwin-arm64:
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(APP)-darwin-arm64 $(MAIN)

# release builds all supported binaries into dist/ and writes SHA256SUMS for
# verifying downloads. Run from a clean tagged checkout, e.g. make release VERSION=v1.2.3.
release: clean-release
	@for target in $(RELEASE_TARGETS); do \
		os=$${target%-*}; arch=$${target#*-}; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags="$(LDFLAGS)" \
			-o dist/$(APP)-$$target $(MAIN) || exit 1; \
	done
	cd dist && sha256sum $(APP)-* > SHA256SUMS

clean-release:
	rm -rf dist
