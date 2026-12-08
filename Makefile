.PHONY: web test vet build verify clean

# The version stamped into the binary: the release tag when HEAD is one,
# otherwise <branch>-<7-char commit>, matching what CI publishes.
VERSION ?= $(shell sh scripts/version.sh)

web:
	cd web && bun install --frozen-lockfile
	cd web && bun run build

test:
	go test -race ./...

vet:
	go vet ./...

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/anxuanzi/QuillDNS/internal/buildinfo.Version=$(VERSION)" -o quilldns ./cmd/quilldns

verify: web test vet
	test -z "$$(gofmt -l cmd internal webassets)"
	go mod tidy
	git diff --exit-code -- go.mod go.sum

clean:
	rm -f quilldns
