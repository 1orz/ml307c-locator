.PHONY: build run tidy fmt vet up up-demo down logs ps migrate

build:
	go build ./...

run: ## run api locally (needs local pg/redis/emqx or DATABASE_URL etc.)
	go run ./cmd/locsrv --mode api

tidy:
	go mod tidy

fmt:
	gofmt -w .

vet:
	go vet ./...

migrate:
	go run ./cmd/locsrv --mode migrate

up: ## one-click stack
	docker compose up --build -d

up-demo: ## stack + device simulator
	docker compose --profile demo up --build -d

down:
	docker compose down

logs:
	docker compose logs -f --tail=100

ps:
	docker compose ps
