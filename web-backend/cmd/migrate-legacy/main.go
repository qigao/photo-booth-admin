package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/migration"
)

func main() {
	var snapshotPath, targetDSN, accountDomain string
	var apply bool
	flag.StringVar(&snapshotPath, "snapshot", "", "legacy migration snapshot JSON")
	flag.StringVar(&targetDSN, "database", "", "existing Go application database DSN")
	flag.StringVar(&accountDomain, "account-domain", "", "account compatibility domain (defaults to ACCOUNT_BASE_DOMAIN or my-photo.xyz)")
	flag.BoolVar(&apply, "apply", false, "write the validated snapshot; without this flag the command is a dry run")
	flag.Parse()

	if strings.TrimSpace(snapshotPath) == "" || strings.TrimSpace(targetDSN) == "" {
		log.Fatal("-snapshot and -database are required")
	}
	if accountDomain == "" {
		accountDomain = os.Getenv("ACCOUNT_BASE_DOMAIN")
	}
	if accountDomain == "" {
		accountDomain = "my-photo.xyz"
	}

	file, err := os.Open(snapshotPath)
	if err != nil {
		log.Fatalf("open snapshot: %v", err)
	}
	defer file.Close()
	var snapshot migration.Snapshot
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		log.Fatalf("decode snapshot: %v", err)
	}

	db, err := database.Open(targetDSN)
	if err != nil {
		log.Fatalf("open target database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Fatalf("inspect target database: %v", err)
	}
	defer sqlDB.Close()
	if !db.Migrator().HasTable(&models.Tenant{}) || !db.Migrator().HasTable(&models.User{}) || !db.Migrator().HasTable(&models.Station{}) {
		log.Fatal("target database is not initialized; start the Go service once and rerun its migrations before importing")
	}

	report, err := migration.ImportSnapshot(db, snapshot, migration.ImportOptions{DryRun: !apply, AccountDomain: accountDomain})
	if err != nil {
		log.Fatalf("legacy snapshot rejected: %v", err)
	}
	encoded, err := json.MarshalIndent(struct {
		Mode string `json:"mode"`
		migration.ImportReport
	}{Mode: map[bool]string{true: "apply", false: "dry-run"}[apply], ImportReport: report}, "", "  ")
	if err != nil {
		log.Fatal(errors.New("encode import report"))
	}
	fmt.Println(string(encoded))
	if !apply {
		fmt.Println("Dry run only; pass -apply after reviewing the report to write records.")
	}
}
