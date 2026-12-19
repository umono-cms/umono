package migration

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// umonoModels are the models of Umono that have a table. A new model gets its
// table from a migration and is added here.
var umonoModels = []any{
	&models.Component{},
	&models.SiteContext{},
	&models.Contract{},
	&models.SitePage{},
	&models.PageDiagnostic{},
	&models.Option{},
	&models.Favicon{},
	&models.Storage{},
	&models.Media{},
	&models.MediaVariant{},
	&models.Secret{},
	&models.Job{},
	&models.AppliedUpdate{},
	&models.AdminAPIToken{},
}

// schemaOf returns the schema of the database without the migrations table,
// as SQLite reports it: for every table, whether its key is AUTOINCREMENT, its
// columns, its indexes and its foreign keys. The columns are sorted by name,
// because GORM reads them by name and a migration that adds a column puts it
// at the end of the table.
func schemaOf(t *testing.T, db *sql.DB) []string {
	t.Helper()

	var schema []string
	tables := rowsOf(t, db, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite%' AND name != 'migrations' ORDER BY name")
	for _, table := range tables {
		queries := []struct{ label, query string }{
			{"autoincrement", fmt.Sprintf("SELECT instr(upper(sql), 'AUTOINCREMENT') > 0 FROM sqlite_master WHERE type = 'table' AND name = '%s'", table)},
			{"column", fmt.Sprintf("SELECT name, type, `notnull`, dflt_value, pk, hidden FROM pragma_table_xinfo('%s') ORDER BY name", table)},
			{"index", fmt.Sprintf("SELECT il.name, il.`unique`, il.origin, il.partial, (SELECT group_concat(name, ',') FROM (SELECT name FROM pragma_index_info(il.name) ORDER BY seqno)) FROM pragma_index_list('%s') il ORDER BY il.name", table)},
			{"foreign key", fmt.Sprintf("SELECT `table`, `from`, `to`, on_update, on_delete, match FROM pragma_foreign_key_list('%s') ORDER BY `from`", table)},
		}
		for _, q := range queries {
			for _, row := range rowsOf(t, db, q.query) {
				schema = append(schema, table+" "+q.label+": "+row)
			}
		}
	}

	return schema
}

// The schema that the migrations set up is the schema that the models of
// GORM expect: AutoMigrate would set up the same tables, columns, indexes and
// foreign keys in an empty database.
func TestMigrationsSetUpTheSchemaOfTheModels(t *testing.T) {
	migrated := newRunTestDB(t)
	if err := Run(context.Background(), migrated); err != nil {
		t.Fatalf("run: %v", err)
	}

	gormDB, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "models.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open the database of the models: %v", err)
	}
	if err := gormDB.AutoMigrate(umonoModels...); err != nil {
		t.Fatalf("set up the tables of the models: %v", err)
	}
	modelsDB, err := gormDB.DB()
	if err != nil {
		t.Fatalf("the database of the models: %v", err)
	}
	t.Cleanup(func() {
		modelsDB.Close()
	})

	got := schemaOf(t, migrated)
	want := schemaOf(t, modelsDB)
	if len(want) == 0 {
		t.Fatal("the models have no schema")
	}

	for _, line := range got {
		if !slices.Contains(want, line) {
			t.Errorf("the migrations set up %q, which the models do not expect", line)
		}
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("the models expect %q, which the migrations do not set up", line)
		}
	}
}
