.PHONY: test-fast run

test-fast:
	go vet ./...
	mvn -q -f sdk/pom.xml package
	SDK_CLASSPATH="$(CURDIR)/sdk/target/classes:$(HOME)/.m2/repository/com/google/code/gson/gson/2.11.0/gson-2.11.0.jar" bash scripts/postgres.sh test

run:
	go run ./cmd/tablet-core

.PHONY: dev dev-token stop-db
.local/authelia:
	bash scripts/build-authelia.sh

dev: .local/authelia
	go build -o .local/server ./cmd/tablet-core
	bash scripts/sso-local.sh
	bash scripts/run-sso.sh

dev-token:
	go build -o .local/server ./cmd/tablet-core
	bash scripts/postgres.sh dev

stop-db:
	bash scripts/postgres.sh stop

.PHONY: admin
admin:
	@test -s .local/admin-password || { echo "Start make dev first"; exit 1; }
	@echo "Local Authelia account: admin. Password in .local/admin-password"
	@open https://tablet.localhost:9443/
