.PHONY: fmt fmt-check vet test build check

fmt:
	gofmt -w .

fmt-check:
	test -z "$$(gofmt -l .)"

vet:
	go vet ./...
	GOOS=windows GOARCH=amd64 go vet ./...

test:
	go test -race -count=1 ./...

build:
	sh packaging/build.sh

check: fmt-check vet test
