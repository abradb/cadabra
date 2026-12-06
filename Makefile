BINARY_NAME=cadabra
GO=go

.PHONY: build test test-integration db-up db-down lint fmt clean

build:
	$(GO) build -o $(BINARY_NAME) .

test:
	$(GO) test ./... -v

test-integration:
	$(GO) test -tags integration ./integration/... ./provider/postgres/ -v -count=1

db-up:
	$(GO) run ./integration/gencerts -dir integration/.certs
	docker compose up -d --wait

db-down:
	docker compose down

lint:
	$(GO) vet ./...

fmt:
	$(GO) fmt ./...

clean:
	rm -f $(BINARY_NAME)
