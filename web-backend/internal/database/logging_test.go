package database

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestApplicationDatabaseLogsErrorsWithoutRoutineQueriesOrBoundValues(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	// Open captures this writer in its logger; restore the process stream before
	// running queries so the assertion covers the production logger alone.
	original := os.Stderr
	os.Stderr = writer
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: applicationLogger()})
	os.Stderr = original
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	const boundValue = "private-bound-value-for-logging-test"
	var value string
	if err := db.Raw("SELECT ?", boundValue).Scan(&value).Error; err != nil || value != boundValue {
		t.Fatalf("successful query: value=%q error=%v", value, err)
	}
	if err := db.Exec("INSERT INTO absent_logging_table (value) VALUES (?)", boundValue).Error; err == nil {
		t.Fatal("expected missing-table error")
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	logged := string(output)
	if strings.Contains(logged, "SELECT") || strings.Contains(logged, boundValue) {
		t.Fatalf("routine SQL or bound values leaked: %s", logged)
	}
	if !strings.Contains(logged, "no such table") || !strings.Contains(logged, "INSERT INTO absent_logging_table") {
		t.Fatalf("database error and parameterized query were not retained: %s", logged)
	}
}
