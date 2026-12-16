.PHONY: test-fast run

test-fast:
	go vet ./...
	mvn -q -f sdk/pom.xml package
	SDK_CLASSPATH="$(CURDIR)/sdk/target/classes:$(HOME)/.m2/repository/com/google/code/gson/gson/2.11.0/gson-2.11.0.jar" bash scripts/postgres.sh test

run:
	go run ./cmd/tablet-core

.PHONY: dev stop-db
dev:
	go build -o .local/server ./cmd/tablet-core
	bash scripts/postgres.sh dev

stop-db:
	bash scripts/postgres.sh stop

.PHONY: admin
admin:
	@test -s .local/admin-token || { echo "Start make dev first"; exit 1; }
	@pbcopy < .local/admin-token
	@echo "Admin key copied to clipboard. Paste it into the login form."
	@open http://127.0.0.1:8787/
