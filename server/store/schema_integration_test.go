//go:build integration

package store_test

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brian-nunez/bkit/rdb"
)

var updateSchema = flag.Bool("update", false, "rewrite the Postgres schema golden file")

// TestSchemaGolden locks the migrated Postgres schema: tables, columns,
// constraints, indexes, and views. A schema change shows up as a golden
// diff in review. Regenerate with
// go test -tags integration ./server/store -run TestSchemaGolden -update.
func TestSchemaGolden(t *testing.T) {
	_, db := newDB(t)
	ctx := t.Context()
	parts := []string{
		`SELECT 'column ' || table_name || '.' || column_name || ' ' || data_type ||
		   CASE WHEN is_nullable = 'NO' THEN ' not null' ELSE '' END ||
		   COALESCE(' default ' || column_default, '')
		 FROM information_schema.columns WHERE table_schema = 'public' AND table_name NOT LIKE 'rdb_%'
		 ORDER BY table_name, column_name`,
		`SELECT 'constraint ' || conrelid::regclass::text || ' ' || conname || ' ' || pg_get_constraintdef(oid)
		 FROM pg_constraint WHERE connamespace = 'public'::regnamespace AND conrelid::regclass::text NOT LIKE 'rdb_%'
		 ORDER BY conrelid::regclass::text, conname`,
		`SELECT 'index ' || indexdef FROM pg_indexes
		 WHERE schemaname = 'public' AND tablename NOT LIKE 'rdb_%' ORDER BY tablename, indexname`,
		`SELECT 'view ' || viewname || ' ' || regexp_replace(definition, '\s+', ' ', 'g') FROM pg_views
		 WHERE schemaname = 'public' ORDER BY viewname`,
	}
	var lines []string
	for _, q := range parts {
		rows, err := rdb.All[string](ctx, db, q)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, rows...)
	}
	got := strings.Join(lines, "\n") + "\n"
	golden := filepath.Join("testdata", "postgres_schema.golden")
	if *updateSchema {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("Postgres schema differs from %s; rerun with -update and review the diff.\n%s", golden, got)
	}
}
