COMPOSE := docker compose -f compose.yaml
LOCAL_DATABASE_URL := postgres://seqguard:seqguard_dev@127.0.0.1:5432/seqguard?sslmode=disable

.PHONY: db api web up down check smoke

db:
	$(COMPOSE) -f compose.dev.yaml up -d --wait --wait-timeout 60 db

api:
	cd backend && DATABASE_URL="$${DATABASE_URL:-$(LOCAL_DATABASE_URL)}" go run ./cmd/server

web:
	npm --prefix frontend run dev

up:
	$(COMPOSE) up -d --build --wait --wait-timeout 60

down:
	$(COMPOSE) down

check:
	cd backend && goroot=$$(go env GOROOT) && files=$$("$$goroot/bin/gofmt" -l cmd internal) && \
		if [ -n "$$files" ]; then printf 'Run gofmt on:\n%s\n' "$$files"; exit 1; fi
	cd backend && go vet ./... && go test ./...
	npm --prefix frontend run typecheck
	npm --prefix frontend run build

smoke:
	sh scripts/smoke.sh
