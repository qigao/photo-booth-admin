package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
)

func main() {
	confirm := flag.Bool("confirm-demo-data", false, "confirm that deterministic demo records may be written")
	flag.Parse()
	if !*confirm {
		fmt.Fprintln(os.Stderr, "refusing to write: pass --confirm-demo-data explicitly")
		os.Exit(2)
	}
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "DATABASE_URL is required")
		os.Exit(2)
	}
	if err := database.Connect(dsn); err != nil {
		fmt.Fprintln(os.Stderr, "connect to application database:", err)
		os.Exit(1)
	}
	summary, err := database.SeedDemoData(database.DB)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(summary); err != nil {
		fmt.Fprintln(os.Stderr, "encode seed summary:", err)
		os.Exit(1)
	}
}
