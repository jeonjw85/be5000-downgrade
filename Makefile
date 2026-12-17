.PHONY: build test vet fmt

build:
	go build -o bin/be5000-downgrade ./cmd/be5000-downgrade

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .
