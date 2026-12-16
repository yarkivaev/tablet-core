.PHONY: test-fast run

test-fast:
	go vet ./...
	mvn -q -f sdk/pom.xml package
	SDK_CLASSPATH="$(CURDIR)/sdk/target/classes:$(HOME)/.m2/repository/com/google/code/gson/gson/2.11.0/gson-2.11.0.jar" go test -count=1 -race -tags sdk -v ./...

run:
	go run ./cmd/tablet-core
