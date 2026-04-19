BINARY_NAME=cadabra
GO=go

.PHONY: build test lint fmt clean

build:
	$(GO) build -o $(BINARY_NAME) .

test:
	$(GO) test ./... -v

lint:
	$(GO) vet ./...

fmt:
	$(GO) fmt ./...

clean:
	rm -f $(BINARY_NAME)
