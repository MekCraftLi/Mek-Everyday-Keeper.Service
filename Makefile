.PHONY: build test vet fmt clean

BIN_DIR := bin

build:
	@mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/keeper-server ./cmd/keeper-server
	go build -o $(BIN_DIR)/keeper ./cmd/keeper
	go build -o $(BIN_DIR)/cattr-migrate ./cmd/cattr-migrate

test:
	go test -race -v ./...

vet:
	go vet ./...

fmt:
	gofmt -s -w .

clean:
	rm -rf $(BIN_DIR)
