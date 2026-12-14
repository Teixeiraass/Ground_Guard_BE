postgres:
	docker run --name postgres16 -p 5433:5432 -e POSTGRES_USER=root -e POSTGRES_PASSWORD=secret -d postgres:16.13-alpine

mosquitto: 
	docker run --name mosquitto -p 1883:1883 -p 9001:9001 -d eclipse-mosquitto:2

createdb: 
	docker exec -it postgres16 createdb --username=root --owner=root ground_guard

dropdb:
	docker exec -it postgres16 dropdb ground_guard

migrateup:
	migrate -path db/migration -database "postgresql://root:secret@localhost:5433/ground_guard?sslmode=disable" -verbose up

migrateup1:
	migrate -path db/migration -database "postgresql://root:secret@localhost:5433/ground_guard?sslmode=disable" -verbose up 1

migratedown: 
	migrate -path db/migration -database "postgresql://root:secret@localhost:5433/ground_guard?sslmode=disable" -verbose down

migratedown1: 
	migrate -path db/migration -database "postgresql://root:secret@localhost:5433/ground_guard?sslmode=disable" -verbose down 1

sqlc: 
	sqlc generate

# Tests never touch the development database: they run against their own,
# created on demand and migrated to the latest version. TEST_DB can be
# overridden (CI points it at its service container).
TEST_DB ?= postgresql://root:secret@localhost:5433/ground_guard_test?sslmode=disable

test-db:
	@docker exec postgres16 psql -U root -d postgres -tAc "SELECT 1 FROM pg_database WHERE datname = 'ground_guard_test'" | grep -q 1 \
		|| docker exec postgres16 psql -U root -d postgres -c "CREATE DATABASE ground_guard_test OWNER root"
	migrate -path db/migration -database "$(TEST_DB)" up

test: test-db
	DB_SOURCE="$(TEST_DB)" go test -count=1 -cover ./...

# Same suite without creating the database (CI provides it).
test-ci:
	migrate -path db/migration -database "$(TEST_DB)" up
	DB_SOURCE="$(TEST_DB)" go test -count=1 -race -cover ./...

# Every migration must apply, revert down to nothing and apply again.
migrate-check:
	@docker exec postgres16 psql -U root -d postgres -qc "DROP DATABASE IF EXISTS gg_migration_check" -c "CREATE DATABASE gg_migration_check OWNER root" >/dev/null
	migrate -path db/migration -database "postgresql://root:secret@localhost:5433/gg_migration_check?sslmode=disable" up
	migrate -path db/migration -database "postgresql://root:secret@localhost:5433/gg_migration_check?sslmode=disable" down -all
	migrate -path db/migration -database "postgresql://root:secret@localhost:5433/gg_migration_check?sslmode=disable" up
	@docker exec postgres16 psql -U root -d postgres -qc "DROP DATABASE gg_migration_check" >/dev/null

lint:
	gofmt -l . | grep -v '^docs/' | (! grep .)
	go vet ./...
	go vet -tags e2e ./e2e/...
	golangci-lint run

# ---- test pyramid -----------------------------------------------------------
UNIT_PKGS = ./internal/... ./util/... ./mqtt/... ./token/... ./push/... ./websocket/...
# Coverage counts only hand-written code (not sqlc output, mocks or swagger docs).
COVER_PKGS = ./internal/...,./util/...,./mqtt/client/...,./mqtt/subscriber/...,./token/...,./push/...,./websocket/...
E2E_DB = postgresql://root:secret@localhost:5433/ground_guard_e2e?sslmode=disable

test-unit:
	go test -count=1 $(UNIT_PKGS)

# Real Postgres, on the dedicated test database.
test-integration: test-db
	DB_SOURCE="$(TEST_DB)" go test -count=1 ./db/...

# Fresh database, every migration applied, real API + Postgres + MQTT broker.
e2e-db:
	docker exec postgres16 psql -U root -d postgres -c "DROP DATABASE IF EXISTS ground_guard_e2e" -c "CREATE DATABASE ground_guard_e2e OWNER root"
	migrate -path db/migration -database "$(E2E_DB)" up

e2e: e2e-db
	DB_SOURCE="$(E2E_DB)" MQTT_CLIENT_ID=ground-guard-e2e go test -tags=e2e -count=1 -v ./e2e/...

coverage:
	mkdir -p coverage
	go test -count=1 -coverpkg=$(COVER_PKGS) -coverprofile=coverage/unit.out ./... >/dev/null
	go tool cover -func=coverage/unit.out | tail -1
	go tool cover -html=coverage/unit.out -o coverage/index.html

# Broker bootstrap: dev CA + TLS certificate, then the dynamic-security
# database with the API user (password = MQTT_PASSWORD from app.env/.env).
mqtt-certs:
	scripts/mqtt-dev-certs.sh

mqtt-init: mqtt-certs
	scripts/mqtt-init.sh
	MQTT_PASSWORD="$${MQTT_PASSWORD:-$$(grep -E '^MQTT_PASSWORD=' app.env | cut -d= -f2-)}" \
		docker compose up -d --force-recreate --no-deps mosquitto

# Mutation testing: how many deliberately injected bugs the tests catch.
mutation:
	gremlins unleash --workers 4 --timeout-coefficient 3 ./internal/service
	gremlins unleash --workers 4 --timeout-coefficient 3 ./internal/middleware
	gremlins unleash --workers 4 --timeout-coefficient 3 ./util

server: 
	go run cmd/server/main.go

mock: 
	mockgen -package mockdb -destination db/mock/store.go github.com/Teixeiraass/ground_guard_be/db/sqlc Store
	mockgen -package mockmqtt -destination mqtt/mock/client.go github.com/Teixeiraass/ground_guard_be/mqtt/client Client

db_docs: 
	dbdocs build docs/db.dbml

db_schema: 
	dbml2sql --postgres -o docs/schema.sql docs/db.dbml

swag:
	swag init -g cmd/server/main.go

# Signs a release OFFLINE. The private key never goes to the API server.
#   make firmware-sign KEY=keys/firmware_signing_dev.pem VERSION=1.1.0 FILE=firmware.bin
firmware-sign:
	go run ./cmd/firmware-sign -key $(KEY) -version $(VERSION) -file $(FILE)

.PHONY: firmware-sign test-db test-ci lint migrate-check postgres createdb dropdb migrateup migrateup1 migratedown migratedown1 sqlc test server mock db_docs db_schema swag mosquitto test-unit test-integration e2e-db e2e coverage mutation mqtt-certs mqtt-init
