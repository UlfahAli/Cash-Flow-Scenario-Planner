.PHONY: test lint migrate seed seed-reset

test:
	go test -race ./...

lint:
	go vet ./...

migrate:
	go run ./cmd/migrate $(or $(ACTION),up)

seed:
	go run ./cmd/seed

seed-reset:
	go run ./cmd/seed --reset $(ARGS)
