package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/liseezn/wp-bot-assistant/relay/migrations"
)

// coreTables 是 0001_init.sql 必须建出的核心表（docs/database-schema.md）。
var coreTables = []string{
	"users",
	"sites",
	"tasks",
	"confirmations",
	"audit_events",
	"schema_migrations",
}

// embeddedMigrationCount 返回二进制内嵌的迁移总数，避免每新增一个迁移就改断言。
func embeddedMigrationCount(t *testing.T, st *Store) int {
	t.Helper()
	status, err := st.MigrateStatus(context.Background())
	if err != nil {
		t.Fatalf("MigrateStatus() error = %v", err)
	}
	return len(status.Pending)
}

func TestMigrateUpFreshDatabase(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	migrations := embeddedMigrationCount(t, st)
	if migrations < 3 {
		t.Fatalf("embedded migrations = %d, want >= 3", migrations)
	}

	newlyApplied, err := st.MigrateUp(ctx)
	if err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	if len(newlyApplied) != migrations {
		t.Fatalf("MigrateUp() applied %d migrations, want %d", len(newlyApplied), migrations)
	}
	if newlyApplied[0].VersionText != "0001" || newlyApplied[0].Name != "init" {
		t.Fatalf("first migration = %+v, want version 0001 name init", newlyApplied[0])
	}
	if newlyApplied[1].VersionText != "0002" || newlyApplied[1].Name != "confirmation_payload" {
		t.Fatalf("second migration = %+v, want version 0002 name confirmation_payload", newlyApplied[1])
	}
	last := newlyApplied[len(newlyApplied)-1]
	if last.VersionText != "0011" || last.Name != "user_content_preferences" {
		t.Fatalf("last migration = %+v, want version 0011 name user_content_preferences", last)
	}
	for _, migration := range newlyApplied {
		if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(migration.Checksum) {
			t.Fatalf("checksum = %q, want lowercase hex sha256", migration.Checksum)
		}
	}

	for _, table := range coreTables {
		if !tableExists(t, st, table) {
			t.Fatalf("table %q does not exist after MigrateUp", table)
		}
	}
	if count := migrationRecordCount(t, st); count != migrations {
		t.Fatalf("schema_migrations rows = %d, want %d", count, migrations)
	}

	applied, expected, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion() error = %v", err)
	}
	if applied != migrations || expected != migrations {
		t.Fatalf("SchemaVersion() = (%d, %d), want (%d, %d)", applied, expected, migrations, migrations)
	}
}

func TestMigrateUpIsIdempotent(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	migrations := embeddedMigrationCount(t, st)

	if _, err := st.MigrateUp(ctx); err != nil {
		t.Fatalf("first MigrateUp() error = %v", err)
	}
	newlyApplied, err := st.MigrateUp(ctx)
	if err != nil {
		t.Fatalf("second MigrateUp() error = %v", err)
	}
	if len(newlyApplied) != 0 {
		t.Fatalf("second MigrateUp() applied %d migrations, want 0", len(newlyApplied))
	}
	if count := migrationRecordCount(t, st); count != migrations {
		t.Fatalf("schema_migrations rows after second MigrateUp = %d, want %d", count, migrations)
	}
}

func TestMigrateUpRejectsTamperedChecksum(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	migrations := embeddedMigrationCount(t, st)

	if _, err := st.MigrateUp(ctx); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	if _, err := st.DB().ExecContext(ctx,
		`UPDATE schema_migrations SET checksum = 'deadbeef' WHERE version = '0001'`); err != nil {
		t.Fatalf("tamper checksum: %v", err)
	}

	_, err := st.MigrateUp(ctx)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("MigrateUp() error = %v, want errors.Is(ErrChecksumMismatch)", err)
	}

	// 不得自动修复：篡改后的记录必须原样保留，等待人工处理。
	var checksum string
	if err := st.DB().QueryRowContext(ctx,
		`SELECT checksum FROM schema_migrations WHERE version = '0001'`).Scan(&checksum); err != nil {
		t.Fatalf("read checksum: %v", err)
	}
	if checksum != "deadbeef" {
		t.Fatalf("checksum = %q, want it untouched (no automatic repair)", checksum)
	}

	// 状态查询必须能识别漂移（启动检查据此拒绝服务），但不修改数据。
	status, err := st.MigrateStatus(ctx)
	if err != nil {
		t.Fatalf("MigrateStatus() error = %v", err)
	}
	if len(status.Applied) != migrations || status.Applied[0].ChecksumOK {
		t.Fatalf("MigrateStatus() applied = %+v, want %d records with the first ChecksumOK=false", status.Applied, migrations)
	}
	if !status.Applied[1].ChecksumOK {
		t.Fatalf("status.Applied[1].ChecksumOK = false, want true (only 0001 was tampered)")
	}
}

func TestMigrateStatusOnEmptyDatabase(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	expected := embeddedMigrationCount(t, st)

	status, err := st.MigrateStatus(ctx)
	if err != nil {
		t.Fatalf("MigrateStatus() error = %v", err)
	}
	if len(status.Applied) != 0 {
		t.Fatalf("applied = %+v, want empty", status.Applied)
	}
	if len(status.Pending) != expected || status.Pending[0].VersionText != "0001" || status.Pending[1].VersionText != "0002" {
		t.Fatalf("pending = %+v, want %d migrations starting with 0001 and 0002", status.Pending, expected)
	}
	if status.SchemaVersion != 0 || status.ExpectedVersion != expected {
		t.Fatalf("versions = (%d, %d), want (0, %d)", status.SchemaVersion, status.ExpectedVersion, expected)
	}

	if applied, want, err := st.SchemaVersion(ctx); err != nil || applied != 0 || want != expected {
		t.Fatalf("SchemaVersion() = (%d, %d), err=%v; want (0, %d)", applied, want, err, expected)
	}
}

func TestMigrateStatusAfterUp(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	migrations := embeddedMigrationCount(t, st)
	if _, err := st.MigrateUp(ctx); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}

	status, err := st.MigrateStatus(ctx)
	if err != nil {
		t.Fatalf("MigrateStatus() error = %v", err)
	}
	if len(status.Applied) != migrations {
		t.Fatalf("applied = %+v, want %d records", status.Applied, migrations)
	}
	if got := status.Applied[0]; got.VersionText != "0001" || got.Name != "init" || !got.ChecksumOK {
		t.Fatalf("applied[0] = %+v, want 0001/init with matching checksum", got)
	}
	if got := status.Applied[1]; got.VersionText != "0002" || got.Name != "confirmation_payload" || !got.ChecksumOK {
		t.Fatalf("applied[1] = %+v, want 0002/confirmation_payload with matching checksum", got)
	}
	if got := status.Applied[0]; got.AppliedAt == "" || !strings.HasSuffix(got.AppliedAt, "Z") {
		t.Fatalf("applied_at = %q, want UTC ISO-8601 with Z suffix", got.AppliedAt)
	}
	if len(status.Pending) != 0 {
		t.Fatalf("pending = %+v, want empty", status.Pending)
	}
}

func TestForeignKeysAreEnforced(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if _, err := st.MigrateUp(ctx); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}

	var foreignKeys int
	if err := st.DB().QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("PRAGMA foreign_keys = %d, want 1", foreignKeys)
	}

	// 非法 site_id 必须被外键约束拒绝（任务不得指向不存在的站点）。
	_, err := st.DB().ExecContext(ctx,
		`INSERT INTO tasks (site_id, user_id, action, payload_hash, idempotency_key)
		 VALUES (999999, 1, 'wp_publish_post', 'hash', 'key-invalid-site')`)
	if err == nil {
		t.Fatal("insert with unknown site_id succeeded, want FOREIGN KEY error")
	}
	if !strings.Contains(strings.ToUpper(err.Error()), "FOREIGN KEY") {
		t.Fatalf("insert error = %v, want a FOREIGN KEY constraint error", err)
	}

	// 正向对照：先建 user 与 site，再插入同一形状的任务必须成功。
	userID := insertReturningID(t, st,
		`INSERT INTO users (display_name) VALUES ('tester')`)
	siteID := insertReturningID(t, st,
		`INSERT INTO sites (url, name, credential_ref) VALUES ('https://example.test', 'Example', 'ref-1')`)
	if _, err := st.DB().ExecContext(ctx,
		`INSERT INTO tasks (site_id, user_id, action, payload_hash, idempotency_key)
		 VALUES (?, ?, 'wp_publish_post', 'hash', 'key-valid')`, siteID, userID); err != nil {
		t.Fatalf("insert with valid references error = %v, want nil", err)
	}

	// site_memberships 同样受外键约束。
	if _, err := st.DB().ExecContext(ctx,
		`INSERT INTO site_memberships (site_id, user_id, role) VALUES (?, ?, 'owner')`,
		siteID+12345, userID); err == nil {
		t.Fatal("insert into site_memberships with unknown site_id succeeded, want FOREIGN KEY error")
	}
}

func TestMigrationFileMatchesDocumentedDDL(t *testing.T) {
	docsPath := filepath.Join("..", "..", "..", "docs", "sql", "0001_init.sql")
	docsBody, err := os.ReadFile(docsPath)
	if err != nil {
		t.Skipf("documented DDL not available (%v); skipping migration/doc drift check", err)
	}
	migrationBody, err := migrations.FS.ReadFile("0001_init.sql")
	if err != nil {
		t.Fatalf("read embedded migration: %v", err)
	}

	want := normalizeDDL(string(docsBody))
	got := normalizeDDL(string(migrationBody))
	if got != want {
		t.Fatalf("relay/migrations/0001_init.sql drifted from docs/sql/0001_init.sql " +
			"(only the leading comment block and the file-level BEGIN IMMEDIATE/COMMIT lines may differ)")
	}
}

func TestReadMigrationsValidatesFilenames(t *testing.T) {
	ok := fstest.MapFS{
		"0010_add_index.sql": &fstest.MapFile{Data: []byte("SELECT 1;\n")},
		"0001_init.sql":      &fstest.MapFile{Data: []byte("SELECT 1;\n")},
	}
	migrated, err := readMigrations(ok)
	if err != nil {
		t.Fatalf("readMigrations() error = %v", err)
	}
	if len(migrated) != 2 {
		t.Fatalf("readMigrations() returned %d migrations, want 2", len(migrated))
	}
	if migrated[0].Version != 1 || migrated[1].Version != 10 {
		t.Fatalf("versions = %d, %d; want 1, 10 (numeric order)", migrated[0].Version, migrated[1].Version)
	}
	if migrated[0].Name != "init" || migrated[1].Name != "add_index" {
		t.Fatalf("names = %q, %q", migrated[0].Name, migrated[1].Name)
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(migrated[0].Checksum) {
		t.Fatalf("checksum = %q, want lowercase hex sha256", migrated[0].Checksum)
	}

	bad := map[string]fstest.MapFS{
		"no version prefix":    {"init.sql": &fstest.MapFile{Data: []byte("SELECT 1;")}},
		"hyphen instead of us": {"0001-init.sql": &fstest.MapFile{Data: []byte("SELECT 1;")}},
		"duplicate version": {
			"0001_init.sql":  &fstest.MapFile{Data: []byte("SELECT 1;")},
			"0001_other.sql": &fstest.MapFile{Data: []byte("SELECT 2;")},
		},
		"empty set": {},
	}
	for name, fsys := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := readMigrations(fsys); err == nil {
				t.Fatal("readMigrations() error = nil, want error")
			}
		})
	}
}

func TestCheckAppliedMatchesBinary(t *testing.T) {
	known := []Migration{{Version: 1, VersionText: "0001", Name: "init", Checksum: "aa"}}
	if err := checkAppliedMatchesBinary(nil, known); err != nil {
		t.Fatalf("checkAppliedMatchesBinary(nil) error = %v, want nil", err)
	}
	if err := checkAppliedMatchesBinary([]AppliedMigration{{Version: 1, VersionText: "0001", Checksum: "aa"}}, known); err != nil {
		t.Fatalf("matching checksum error = %v, want nil", err)
	}
	if err := checkAppliedMatchesBinary([]AppliedMigration{{Version: 1, VersionText: "0001", Checksum: "bb"}}, known); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("mismatched checksum error = %v, want ErrChecksumMismatch", err)
	}
	if err := checkAppliedMatchesBinary([]AppliedMigration{{Version: 2, VersionText: "0002", Checksum: "aa"}}, known); !errors.Is(err, ErrMissingMigration) {
		t.Fatalf("unknown version error = %v, want ErrMissingMigration", err)
	}
}

func normalizeDDL(sqlText string) string {
	lines := strings.Split(sqlText, "\n")
	normalized := make([]string, 0, len(lines))
	inSchemaBody := false
	for _, line := range lines {
		// 文件头注释块允许改写：两者都从其后的「通用约定」注释块开始逐字比较。
		if !inSchemaBody {
			if strings.HasPrefix(line, "-- 通用约定") {
				inSchemaBody = true
			} else {
				continue
			}
		}
		switch strings.TrimSpace(line) {
		case "BEGIN IMMEDIATE;", "COMMIT;":
			// 迁移器自带事务包裹，文件级事务控制语句允许移除。
			continue
		}
		normalized = append(normalized, line)
	}
	return strings.TrimRight(strings.Join(normalized, "\n"), "\n")
}

func tableExists(t *testing.T, st *Store, name string) bool {
	t.Helper()
	var count int
	if err := st.DB().QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&count); err != nil {
		t.Fatalf("inspect sqlite_master for %q: %v", name, err)
	}
	return count > 0
}

func migrationRecordCount(t *testing.T, st *Store) int {
	t.Helper()
	var count int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("count schema_migrations: %v", err)
	}
	return count
}

func insertReturningID(t *testing.T, st *Store, statement string, args ...any) int64 {
	t.Helper()
	result, err := st.DB().Exec(statement, args...)
	if err != nil {
		t.Fatalf("exec %q: %v", statement, err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}
	return id
}
