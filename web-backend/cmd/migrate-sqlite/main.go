package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	_ "github.com/glebarez/go-sqlite"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const aclKey = "FLOWIE_DEVICE_ACL_TEMPLATE"

var errRehearsal = errors.New("rollback verified rehearsal")

func main() {
	mainPath := flag.String("main", "", "consistent snapshot of the Go application SQLite database")
	configPath := flag.String("config", "", "consistent snapshot of the Go configuration SQLite database")
	aclPath := flag.String("acl-file", "", "text copy of the previously saved device ACL, when one exists")
	apply := flag.Bool("apply", false, "commit the import; otherwise verify it and roll back")
	flag.Parse()
	if *mainPath == "" || *configPath == "" {
		log.Fatal("-main and -config are required")
	}
	if err := run(*mainPath, *configPath, *aclPath, *apply); err != nil {
		log.Fatal(err)
	}
}

func run(mainPath, configPath, aclPath string, apply bool) error {
	ctx := context.Background()
	mainDB, err := openSnapshot(ctx, mainPath)
	if err != nil {
		return fmt.Errorf("main snapshot: %w", err)
	}
	defer mainDB.Close()
	configDB, err := openSnapshot(ctx, configPath)
	if err != nil {
		return fmt.Errorf("configuration snapshot: %w", err)
	}
	defer configDB.Close()
	if err := verifySavedACL(ctx, configDB, aclPath); err != nil {
		return err
	}

	target, err := database.Open(os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	conn, err := target.DB()
	if err != nil {
		return err
	}
	defer conn.Close()
	target = target.Session(&gorm.Session{Logger: logger.Discard}).WithContext(ctx)

	var imported int64
	var tables int
	err = target.Transaction(func(tx *gorm.DB) error {
		var existing int64
		if err := tx.Raw("SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()").Scan(&existing).Error; err != nil {
			return err
		}
		if existing != 0 {
			return errors.New("target PostgreSQL schema must be empty")
		}

		database.DB = tx
		if err := database.Migrate(); err != nil {
			return err
		}
		var foreignKeys []struct{ TableName, ConstraintName string }
		if err := tx.Raw(`
			SELECT c.relname AS table_name, con.conname AS constraint_name
			FROM pg_constraint con
			JOIN pg_class c ON c.oid = con.conrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = current_schema() AND con.contype = 'f' AND NOT con.condeferrable
		`).Scan(&foreignKeys).Error; err != nil {
			return err
		}
		// Check relationships after all related tables have been populated.
		for _, key := range foreignKeys {
			ddl := "ALTER TABLE " + identifier(key.TableName) + " ALTER CONSTRAINT " + identifier(key.ConstraintName)
			if err := tx.Exec(ddl + " DEFERRABLE").Error; err != nil {
				return err
			}
		}
		if err := tx.Exec("SET CONSTRAINTS ALL DEFERRED").Error; err != nil {
			return err
		}
		for _, snapshot := range []struct {
			db     *sql.DB
			config bool
		}{{mainDB, false}, {configDB, true}} {
			names, err := snapshotTables(ctx, snapshot.db)
			if err != nil {
				return err
			}
			if snapshot.config && (len(names) != 1 || names[0] != "system_configs") {
				return errors.New("configuration snapshot must contain only system_configs")
			}
			if !snapshot.config {
				for _, required := range []string{"tenants", "users", "stations"} {
					found := false
					for _, name := range names {
						found = found || name == required
					}
					if !found {
						return fmt.Errorf("application snapshot is missing %s", required)
					}
				}
			}
			for _, table := range names {
				count, err := importTable(ctx, tx, snapshot.db, table, snapshot.config)
				if err != nil {
					return fmt.Errorf("import %s: %w", table, err)
				}
				tables++
				imported += count
				if count != 0 {
					log.Printf("Verified %s: %d rows", table, count)
				}
			}
		}
		if err := tx.Exec("SET CONSTRAINTS ALL IMMEDIATE").Error; err != nil {
			return fmt.Errorf("verify foreign keys: %w", err)
		}
		for _, key := range foreignKeys {
			ddl := "ALTER TABLE " + identifier(key.TableName) + " ALTER CONSTRAINT " + identifier(key.ConstraintName)
			if err := tx.Exec(ddl + " NOT DEFERRABLE").Error; err != nil {
				return err
			}
		}
		// Config IDs are copied explicitly, so advance the identity sequence
		// before the first settings write by the migrated application.
		if err := tx.Exec(`
			SELECT setval(pg_get_serial_sequence('system_configs', 'id'), max(id))
			FROM system_configs HAVING count(*) > 0
		`).Error; err != nil {
			return fmt.Errorf("advance configuration ID sequence: %w", err)
		}
		if !apply {
			return errRehearsal
		}
		return nil
	})
	if err != nil && !errors.Is(err, errRehearsal) {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			// PostgreSQL messages can contain values from the private backup.
			return redactPostgresError(err, pgErr)
		}
		return err
	}
	if apply {
		log.Printf("Committed %d rows across %d source tables", imported, tables)
	} else {
		log.Printf("Verified %d rows across %d source tables and rolled back", imported, tables)
	}
	return nil
}

func openSnapshot(ctx context.Context, path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	location := filepath.ToSlash(absolute)
	if filepath.VolumeName(absolute) != "" && !strings.HasPrefix(location, "/") {
		location = "/" + location
	}
	dsn := url.URL{Scheme: "file", Path: location, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	var result string
	err = db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result)
	if err != nil || result != "ok" {
		db.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("SQLite quick_check failed")
	}
	return db, nil
}

func verifySavedACL(ctx context.Context, config *sql.DB, path string) error {
	var saved string
	err := config.QueryRowContext(ctx, "SELECT value FROM system_configs WHERE key = ?", aclKey).Scan(&saved)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && saved == "") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read saved device ACL: %w", err)
	}
	if path == "" {
		return errors.New("saved device ACL found; export it to a protected text file and supply -acl-file")
	}
	if err := mqttsync.LoadDeviceACLTemplateFile(path); err != nil {
		return err
	}
	if mqttsync.DeviceACLTemplateOverride() != strings.TrimSuffix(strings.ReplaceAll(saved, "\r\n", "\n"), "\n") {
		return errors.New("the supplied ACL file does not match the saved SQLite template")
	}
	return nil
}

func snapshotTables(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT GLOB 'sqlite_*' ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

type pgColumn struct {
	Name string
	Type string
}

func importTable(ctx context.Context, target *gorm.DB, source *sql.DB, table string, config bool) (int64, error) {
	var targetColumns []pgColumn
	if err := target.Raw(
		"SELECT attname AS name, format_type(atttypid, atttypmod) AS type FROM pg_attribute WHERE attrelid = to_regclass(?) AND attnum > 0 AND NOT attisdropped",
		identifier(table),
	).Scan(&targetColumns).Error; err != nil {
		return 0, err
	}
	if len(targetColumns) == 0 {
		return 0, errors.New("table does not exist in target schema")
	}
	types := make(map[string]string, len(targetColumns))
	for _, column := range targetColumns {
		types[column.Name] = column.Type
	}

	query := "SELECT * FROM " + identifier(table)
	var args []any
	if config {
		// Infrastructure values were moved to deployment settings. The old
		// snapshot is retained for rollback and any still-needed values.
		query += " WHERE key NOT IN (?, ?, ?, ?, ?, ?, ?, ?, ?)"
		args = []any{aclKey, "DATABASE_URL", "flowie_control_endpoint", "flowie_management_business_domain",
			"flowie_management_password", "flowie_management_principal", "flowie_management_rpc_endpoint",
			"mqtt_broker_endpoint", "rustfs_admin_settings"}
	}
	rows, err := source.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	sourceColumns, err := rows.Columns()
	if err != nil {
		return 0, err
	}
	var names, casts []string
	var positions []int
	for i, column := range sourceColumns {
		columnType, ok := types[column]
		if !ok {
			switch table + "." + column {
			case "stations.identifier", "tenants.billing_plan", "device_topic_traces.dispatch_id":
				continue // Removed by the application's schema migrations.
			default:
				return 0, fmt.Errorf("source column %s has no target column", column)
			}
		}
		names = append(names, identifier(column))
		casts = append(casts, "CAST(CAST(? AS text) AS "+columnType+")")
		positions = append(positions, i)
	}
	if len(names) == 0 {
		return 0, errors.New("no source columns to import")
	}
	values := make([]any, len(sourceColumns))
	dest := make([]any, len(values))
	for i := range dest {
		dest[i] = &values[i]
	}
	prefix := "INSERT INTO " + identifier(table) + " (" + strings.Join(names, ", ") + ") VALUES "
	tuple := "(" + strings.Join(casts, ", ") + ")"
	const batchSize = 50
	var count int64
	var tuples []string
	parameters := make([]any, 0, batchSize*len(names))
	flush := func() error {
		result := target.Exec(prefix+strings.Join(tuples, ", "), parameters...)
		if result.Error != nil {
			return fmt.Errorf("rows %d-%d: %w", count+1, count+int64(len(tuples)), result.Error)
		}
		if result.RowsAffected != int64(len(tuples)) {
			return fmt.Errorf("expected %d inserted rows, inserted %d", len(tuples), result.RowsAffected)
		}
		count += result.RowsAffected
		tuples = tuples[:0]
		parameters = parameters[:0]
		return nil
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return 0, err
		}
		tuples = append(tuples, tuple)
		for _, i := range positions {
			parameters = append(parameters, postgresText(values[i], types[sourceColumns[i]]))
		}
		if len(tuples) == batchSize {
			if err := flush(); err != nil {
				return 0, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(tuples) != 0 {
		if err := flush(); err != nil {
			return 0, err
		}
	}
	var actual int64
	if err := target.Raw("SELECT count(*) FROM " + identifier(table)).Scan(&actual).Error; err != nil {
		return 0, err
	}
	if actual != count {
		return 0, fmt.Errorf("expected %d imported rows, found %d", count, actual)
	}
	return count, nil
}

func identifier(raw string) string {
	return "\"" + strings.ReplaceAll(raw, "\"", "\"\"") + "\""
}

func postgresText(value any, targetType string) any {
	switch v := value.(type) {
	case nil:
		return nil
	case []byte:
		if targetType == "bytea" {
			return "\\x" + hex.EncodeToString(v)
		}
		return string(v)
	case time.Time:
		return v.Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(v)
	}
}

func redactPostgresError(err error, pgErr *pgconn.PgError) error {
	context := strings.TrimSuffix(err.Error(), pgErr.Error())
	return fmt.Errorf("%sPostgreSQL SQLSTATE %s (table=%s column=%s constraint=%s)",
		context, pgErr.Code, pgErr.TableName, pgErr.ColumnName, pgErr.ConstraintName)
}
