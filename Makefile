GO ?= go
OUT ?= bin
.PHONY: build check run
build:
	mkdir -p "$(OUT)"
	CGO_ENABLED=0 $(GO) build -mod=readonly -buildvcs=false -trimpath -ldflags="-s -w" -o "$(OUT)/" ./cmd/...
check:
	$(GO) mod verify
	$(GO) vet -buildvcs=false ./...
	@files="$$(gofmt -l cmd internal)" && { [ -z "$$files" ] || { printf "%s\n" "$$files"; exit 1; }; }
run:
	$(GO) run -buildvcs=false ./cmd/broka-setup
