package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/migrations"
)

// 迁移约定：
//   - 文件名 NNNN_name.sql，按数字版本升序执行，只向前，不回滚 schema；
//   - schema_migrations(version, name, checksum, applied_at, execution_ms) 由 0001_init.sql
//     创建，迁移器不重复定义 DDL（避免两处 schema 漂移），只在同一事务内写记录；
//   - 已应用版本的 checksum 与二进制内嵌文件不一致时直接报错，不自动修复。
//     该机制用于发现「迁移文件被改过」或「文档/迁移漂移」。
//
// 与 docs/sql/0001_init.sql 的对应关系：relay/migrations/0001_init.sql 是迁移权威版本，
// 两者除文件头注释与文件级 BEGIN IMMEDIATE/COMMIT 两行（迁移器自带事务包裹）外逐字一致。

// timestampLayout 是数据库内所有时间列的格式：UTC ISO-8601、毫秒精度、Z 后缀。
const timestampLayout = "2006-01-02T15:04:05.000Z"

// migrationFilePattern 约束迁移文件名，版本号至少 4 位数字以便排序与阅读。
var migrationFilePattern = regexp.MustCompile(`^([0-9]{4,})_([A-Za-z0-9_]+)\.sql$`)

// 迁移相关哨兵错误，便于调用方（CLI、测试）用 errors.Is 分类处理。
var (
	// ErrChecksumMismatch 表示已应用版本的脚本内容与数据库记录不一致。
	ErrChecksumMismatch = errors.New("migration checksum mismatch")
	// ErrMissingMigration 表示数据库里已应用的版本在当前二进制中不存在（二进制过旧）。
	ErrMissingMigration = errors.New("applied migration missing from this binary")
	// ErrOutOfOrderMigration 表示还有比已应用版本更旧的待应用迁移（顺序异常）。
	ErrOutOfOrderMigration = errors.New("pending migration is older than an applied version")
)

// Migration 描述一个内嵌迁移脚本。
type Migration struct {
	Version     int
	VersionText string
	Name        string
	Filename    string
	Checksum    string
	SQL         string
}

// AppliedMigration 描述 schema_migrations 中的一条记录。
type AppliedMigration struct {
	Version     int
	VersionText string
	Name        string
	Checksum    string
	// ChecksumOK 表示该版本的脚本内容与内嵌文件一致；false 即发生漂移。
	ChecksumOK  bool
	AppliedAt   string
	ExecutionMS int64
}

// Status 是迁移状态快照，供 CLI 打印与启动检查使用。
type Status struct {
	Applied         []AppliedMigration
	Pending         []Migration
	SchemaVersion   int
	ExpectedVersion int
}

// loadMigrations 读取并解析内嵌迁移脚本（进程内只解析一次）。
var loadMigrations = sync.OnceValues(func() ([]Migration, error) {
	return readMigrations(migrations.FS)
})

// readMigrations 从 fsys 读取 *.sql 迁移文件，按数字版本升序返回。
func readMigrations(fsys fs.FS) ([]Migration, error) {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("store: list migrations: %w", err)
	}
	if len(names) == 0 {
		return nil, errors.New("store: no migration files embedded")
	}

	seen := make(map[int]string, len(names))
	out := make([]Migration, 0, len(names))
	for _, name := range names {
		matches := migrationFilePattern.FindStringSubmatch(name)
		if matches == nil {
			return nil, fmt.Errorf("store: migration filename %q must match NNNN_name.sql", name)
		}
		version, err := strconv.Atoi(matches[1])
		if err != nil || version < 1 {
			return nil, fmt.Errorf("store: migration filename %q has an invalid version", name)
		}
		if previous, duplicate := seen[version]; duplicate {
			return nil, fmt.Errorf("store: migration version %d is used by both %q and %q", version, previous, name)
		}
		seen[version] = name

		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("store: read migration %q: %w", name, err)
		}
		sum := sha256.Sum256(body)
		out = append(out, Migration{
			Version:     version,
			VersionText: matches[1],
			Name:        matches[2],
			Filename:    name,
			Checksum:    hex.EncodeToString(sum[:]),
			SQL:         string(body),
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// SchemaVersion 返回已应用的最高版本与二进制期望版本，供启动检查与 /readyz 使用。
func (s *Store) SchemaVersion(ctx context.Context) (applied, expected int, err error) {
	status, err := s.MigrateStatus(ctx)
	if err != nil {
		return 0, 0, err
	}
	return status.SchemaVersion, status.ExpectedVersion, nil
}

// MigrateStatus 返回已应用与待应用的迁移列表（只读，不修改数据库）。
func (s *Store) MigrateStatus(ctx context.Context) (*Status, error) {
	return s.status(ctx, s.db)
}

// MigrateUp 应用所有未应用的迁移，返回本次实际应用的记录。
//
// 每条迁移在独立事务内执行：迁移脚本与其 schema_migrations 记录同事务提交，
// 任一步失败整体回滚，数据库保持在上一个已应用版本。调用两次是幂等的 no-op。
func (s *Store) MigrateUp(ctx context.Context) ([]AppliedMigration, error) {
	known, err := loadMigrations()
	if err != nil {
		return nil, err
	}

	// 先核对「数据库已应用」与「二进制内嵌」是否一致：漂移或二进制过旧都 fail closed，
	// 不做任何自动修复（docs/database-schema.md「迁移」）。
	applied, err := readApplied(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if err := checkAppliedMatchesBinary(applied, known); err != nil {
		return nil, err
	}

	appliedVersions := make(map[int]bool, len(applied))
	maxApplied := 0
	for _, record := range applied {
		appliedVersions[record.Version] = true
		if record.Version > maxApplied {
			maxApplied = record.Version
		}
	}

	var newlyApplied []AppliedMigration
	for _, migration := range known {
		if appliedVersions[migration.Version] {
			continue
		}
		if migration.Version < maxApplied {
			return newlyApplied, fmt.Errorf("%w: %s is older than applied version %d",
				ErrOutOfOrderMigration, migration.Filename, maxApplied)
		}
		record, err := s.applyOne(ctx, migration)
		if err != nil {
			return newlyApplied, err
		}
		newlyApplied = append(newlyApplied, record)
	}
	return newlyApplied, nil
}

// applyOne 在单个事务内执行一条迁移并写入 schema_migrations 记录。
func (s *Store) applyOne(ctx context.Context, migration Migration) (AppliedMigration, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AppliedMigration{}, fmt.Errorf("store: begin transaction for %s: %w", migration.Filename, err)
	}
	// 提交成功后 Rollback 返回 sql.ErrTxDone，忽略即可；失败路径由它保证回滚。
	defer func() { _ = tx.Rollback() }()

	started := time.Now()
	if _, err := tx.ExecContext(ctx, migration.SQL); err != nil {
		return AppliedMigration{}, fmt.Errorf("store: apply migration %s: %w", migration.Filename, err)
	}
	executionMS := time.Since(started).Milliseconds()
	if executionMS < 0 {
		executionMS = 0
	}
	appliedAt := time.Now().UTC().Format(timestampLayout)

	// schema_migrations 由 0001_init.sql 建立；首次迁移时该表在本事务内刚刚创建，
	// 因此记录写入与建表同事务，不会出现「表已建但无迁移记录」的半成品状态。
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name, checksum, applied_at, execution_ms) VALUES (?, ?, ?, ?, ?)`,
		migration.VersionText, migration.Name, migration.Checksum, appliedAt, executionMS,
	); err != nil {
		return AppliedMigration{}, fmt.Errorf("store: record migration %s: %w", migration.Filename, err)
	}

	if err := tx.Commit(); err != nil {
		return AppliedMigration{}, fmt.Errorf("store: commit migration %s: %w", migration.Filename, err)
	}

	return AppliedMigration{
		Version:     migration.Version,
		VersionText: migration.VersionText,
		Name:        migration.Name,
		Checksum:    migration.Checksum,
		ChecksumOK:  true,
		AppliedAt:   appliedAt,
		ExecutionMS: executionMS,
	}, nil
}

// status 组装迁移状态快照。q 允许在事务内复用。
func (s *Store) status(ctx context.Context, q queryer) (*Status, error) {
	known, err := loadMigrations()
	if err != nil {
		return nil, err
	}
	applied, err := readApplied(ctx, q)
	if err != nil {
		return nil, err
	}

	status := &Status{
		Applied: make([]AppliedMigration, 0, len(applied)),
		Pending: make([]Migration, 0, len(known)),
		// known 已按版本升序，最后一条即二进制期望的 schema 版本。
		ExpectedVersion: known[len(known)-1].Version,
	}

	embedded := make(map[int]Migration, len(known))
	for _, migration := range known {
		embedded[migration.Version] = migration
	}

	appliedVersions := make(map[int]bool, len(applied))
	for _, record := range applied {
		migration, ok := embedded[record.Version]
		record.ChecksumOK = ok && strings.EqualFold(migration.Checksum, record.Checksum)
		status.Applied = append(status.Applied, record)
		appliedVersions[record.Version] = true
		if record.Version > status.SchemaVersion {
			status.SchemaVersion = record.Version
		}
	}

	for _, migration := range known {
		if !appliedVersions[migration.Version] {
			status.Pending = append(status.Pending, migration)
		}
	}
	return status, nil
}

// queryer 抽象 *sql.DB 与 *sql.Tx 的只读查询能力。
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// schemaMigrationsExists 判断迁移元数据表是否已创建。
// 空库（尚未执行任何迁移）时返回 false，status 视为零已应用版本。
func schemaMigrationsExists(ctx context.Context, q queryer) (bool, error) {
	var count int
	err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("store: inspect sqlite_master: %w", err)
	}
	return count > 0, nil
}

// readApplied 读取已应用迁移记录，按版本升序返回；表不存在时返回空列表。
func readApplied(ctx context.Context, q queryer) ([]AppliedMigration, error) {
	exists, err := schemaMigrationsExists(ctx, q)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}

	rows, err := q.QueryContext(ctx,
		`SELECT version, name, checksum, applied_at, execution_ms FROM schema_migrations ORDER BY CAST(version AS INTEGER)`,
	)
	if err != nil {
		return nil, fmt.Errorf("store: read schema_migrations: %w", err)
	}
	defer rows.Close()

	var out []AppliedMigration
	for rows.Next() {
		var (
			versionText string
			name        string
			checksum    string
			appliedAt   string
			executionMS int64
		)
		if err := rows.Scan(&versionText, &name, &checksum, &appliedAt, &executionMS); err != nil {
			return nil, fmt.Errorf("store: scan schema_migrations: %w", err)
		}
		version, err := strconv.Atoi(versionText)
		if err != nil || version < 1 {
			// 元数据被人工改坏时不做「猜测式修复」，直接失败。
			return nil, fmt.Errorf("store: schema_migrations contains an invalid version %q", versionText)
		}
		out = append(out, AppliedMigration{
			Version:     version,
			VersionText: versionText,
			Name:        name,
			Checksum:    checksum,
			AppliedAt:   appliedAt,
			ExecutionMS: executionMS,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate schema_migrations: %w", err)
	}
	return out, nil
}

// checkAppliedMatchesBinary 校验数据库已应用版本与内嵌迁移是否一一对应。
func checkAppliedMatchesBinary(applied []AppliedMigration, known []Migration) error {
	embedded := make(map[int]Migration, len(known))
	for _, migration := range known {
		embedded[migration.Version] = migration
	}
	for _, record := range applied {
		migration, ok := embedded[record.Version]
		if !ok {
			return fmt.Errorf("%w: version %s (%s) is applied but not present in this binary",
				ErrMissingMigration, record.VersionText, record.Name)
		}
		if !strings.EqualFold(migration.Checksum, record.Checksum) {
			return fmt.Errorf("%w: version %s (%s) changed after it was applied; "+
				"restore the migration file or repair the database manually, automatic repair is not supported",
				ErrChecksumMismatch, record.VersionText, record.Name)
		}
	}
	return nil
}
