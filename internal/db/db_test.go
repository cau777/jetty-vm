package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrationsUseLegacyVersions(t *testing.T) {
	for _, tc := range []struct {
		name       string
		initialSQL string
		migrate    func(*sql.DB) error
		lastTable  string
	}{
		{"state", "migrations/0001_init.sql", MigrateState, "reverse_forwards"},
		{"requests", "requests_migrations/0001_init.sql", MigrateRequests, "http_requests"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, origin := range []string{"fresh", "legacy"} {
				t.Run(origin, func(t *testing.T) {
					conn, err := Open(filepath.Join(t.TempDir(), tc.name+".sqlite"))
					if err != nil {
						t.Fatal(err)
					}
					defer conn.Close()

					const originalAppliedAt = "2026-10-01T12:00:00+00:00"
					if origin == "legacy" {
						initialSQL, err := migrationsFS.ReadFile(tc.initialSQL)
						if err != nil {
							t.Fatal(err)
						}
						if _, err := conn.Exec(string(initialSQL)); err != nil {
							t.Fatal(err)
						}
						if _, err := conn.Exec(`CREATE TABLE schema_migrations (
							version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL
						)`); err != nil {
							t.Fatal(err)
						}
						if _, err := conn.Exec(`INSERT INTO schema_migrations VALUES (1, ?)`, originalAppliedAt); err != nil {
							t.Fatal(err)
						}
					}

					for run := 1; run <= 2; run++ {
						if err := tc.migrate(conn); err != nil {
							t.Fatalf("migration run %d: %v", run, err)
						}
					}
					var appliedAt string
					if err := conn.QueryRow(`SELECT applied_at FROM schema_migrations WHERE version = 1`).Scan(&appliedAt); err != nil {
						t.Fatal(err)
					}
					if origin == "legacy" && appliedAt != originalAppliedAt {
						t.Fatalf("initial migration timestamp changed to %q", appliedAt)
					}
					var textVersions int
					if err := conn.QueryRow(`SELECT count(*) FROM schema_migrations WHERE typeof(version) != 'integer'`).Scan(&textVersions); err != nil {
						t.Fatal(err)
					}
					if textVersions != 0 {
						t.Fatalf("found %d non-integer migration version(s)", textVersions)
					}
					var migrated bool
					if err := conn.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = ?)`, tc.lastTable).Scan(&migrated); err != nil {
						t.Fatal(err)
					}
					if !migrated {
						t.Fatalf("expected table %s after migration", tc.lastTable)
					}
				})
			}
		})
	}
}
