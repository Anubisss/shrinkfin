# Shrinkfin developer tasks.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
IMAGE   ?= shrinkfin

# golangci-lint, pinned to the version CI uses. `go run` builds it on first
# use (cached afterwards), so nothing needs installing. Override with an
# installed binary: make lint GOLANGCI_LINT=golangci-lint
GOLANGCI_LINT ?= go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0

.PHONY: dev dev-api dev-web web build lint lint-web lint-go format test run docker-build docker-run clean

## dev: run the Go API (:8080) and the Vite dev server (:5173) together
dev:
	@$(MAKE) -j2 dev-api dev-web

dev-api: web/dist/index.html
	go run .

dev-web:
	cd web && npm install --no-audit --no-fund && npm run dev

## web: build the frontend into web/dist (embedded into the binary)
web:
	cd web && npm ci --no-audit --no-fund && npm run build

# Go can't compile without web/dist (go:embed), so targets that compile Go
# build the UI first if it has never been built.
web/dist/index.html:
	$(MAKE) web

## build: build the single binary with the embedded UI into bin/
build: web
	go build -trimpath -ldflags "-s -w -X shrinkfin/internal/server.Version=$(VERSION)" -o bin/shrinkfin .

## lint: lint and check formatting of the frontend and the Go code
lint: lint-web lint-go

## lint-web: oxlint (type-aware) + Prettier check
lint-web:
	cd web && npm run lint && npm run format:check

## lint-go: gofmt check, go vet, golangci-lint (config: .golangci.yml)
lint-go: web/dist/index.html
	@test -z "$$(gofmt -l .)" || { echo "not gofmt-formatted:"; gofmt -l .; exit 1; }
	go vet ./...
	$(GOLANGCI_LINT) run ./...

## format: format the frontend (Prettier) and the Go code (gofmt)
format:
	cd web && npm run format
	gofmt -w .

## test: all linters, then build and test the Go code (with the race detector)
test: lint
	go build ./...
	go test -race ./...

## run: build and run locally (reads .env)
run: build
	./bin/shrinkfin

## docker-build: build the image (linux/amd64, the only supported platform)
docker-build:
	docker buildx build --platform linux/amd64 --build-arg VERSION=$(VERSION) -t $(IMAGE):latest --load .

## docker-run: run the image locally with .env and ./output (no iGPU: browse only)
docker-run:
	mkdir -p output
	docker run --rm -it --init --user "$$(id -u):$$(id -g)" -p 8080:8080 --env-file .env -e OUTPUT_DIR=/app/data -v "$(PWD)/output:/app/data" $(IMAGE):latest

clean:
	rm -rf bin web/dist
