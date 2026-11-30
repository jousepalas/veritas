.PHONY: run build test fmt
run:
	go run .
build:
	go build -o bin/veritas .
test:
	go test ./...
fmt:
	gofmt -w .
