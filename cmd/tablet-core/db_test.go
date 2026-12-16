package main

import (
	"database/sql"
	"os"
	"testing"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TABLET_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("use make test-fast with an isolated PostgreSQL cluster")
	}
	db, err := openDB(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
