.PHONY: test lint migrate seed

test:
	go test -race ./...

lint:
	go vet ./...

migrate:
	go run ./cmd/migrate $(or $(ACTION),up)

seed:
	go run ./cmd/seed
