.PHONY: test lint build demo analyze fixture-check

test:
	go test ./...
lint:
	go vet ./...
build:
	mkdir -p dist
	CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o dist/impactguard ./cmd/impactguard
demo:
	go run ./cmd/impactguard serve -fixture fixtures/homelab.json
analyze:
	go run ./cmd/impactguard analyze -fixture fixtures/homelab.json -node pool:cache_apps
fixture-check:
	go run ./cmd/impactguard validate -fixture fixtures/homelab.json
