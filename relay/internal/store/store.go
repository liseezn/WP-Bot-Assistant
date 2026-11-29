// Package store 负责 Relay 的 SQLite 持久化：连接与 PRAGMA、只向前迁移、就绪检查。
//
// 依赖约束（docs/queue-and-recovery.md「SQLite 要求」）：
//   - 启用外键、设置 busy_timeout、按需启用 WAL；
//   - 单写进程语义，V1.0 不支持多实例并发写入。
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	// modernc.org/sqlite 是纯 Go SQLite 驱动，不启用 cgo。
	_ "modernc.org/sqlite" // 注册驱动名 "sqlite"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
)

// driverName 是 modernc.org/sqlite 注册的驱动名。
const driverName = "sqlite"

// pragmaDSNKey 是 modernc.org/sqlite DSN 中「连接级 PRAGMA」的查询参数名。
const pragmaDSNKey = "_pragma"

// openTimeout 限制打开数据库（含首次 PRAGMA 校验）的等待上限。
const openTimeout = 10 * time.Second

// Store 是 Relay 的 SQLite 句柄，所有持久化访问都经由此类型。
type Store struct {
	db   *sql.DB
	path string
}

// Open 打开（必要时创建）SQLite 数据库并完成连接级配置。
//
// 行为：
//   - 创建父目录（0700），并把数据库文件收紧到 0600（docs/development.md 4.2）；
//   - PRAGMA foreign_keys=ON、PRAGMA busy_timeout=<DB_BUSY_TIMEOUT_MS>；
//   - DB_WAL_ENABLED=true 时执行 PRAGMA journal_mode=WAL，且必须确认真的生效
//     （部分网络/overlay 文件系统上 WAL 不可用，按 fail closed 报错）。
//
// 错误信息只带数据库文件路径，不回显 DSN 与查询参数。
func Open(cfg config.Config) (*Store, error) {
	if strings.TrimSpace(cfg.DatabasePath) == "" {
		return nil, errors.New("store: DATABASE_PATH is required")
	}
	if cfg.DBBusyTimeoutMS <= 0 {
		return nil, errors.New("store: DB_BUSY_TIMEOUT_MS must be positive")
	}

	dbPath, err := filepath.Abs(cfg.DatabasePath)
	if err != nil {
		return nil, fmt.Errorf("store: resolve database path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("store: create database directory: %w", err)
	}

	db, err := sql.Open(driverName, buildDSN(dbPath, cfg.DBBusyTimeoutMS))
	if err != nil {
		return nil, fmt.Errorf("store: open database %q: %w", dbPath, err)
	}

	// SQLite 是单写者模型，Relay 是进程内唯一写者。把连接池限制为 1 条连接：
	//   - 进程内不会出现两条连接互相等写锁导致的 SQLITE_BUSY / 死锁；
	//   - 所有语句共用同一条已配置 PRAGMA 的连接，行为与 sqlite3 CLI 默认值可区分。
	// 多实例并发不在 V1.0 范围内（docs/queue-and-recovery.md）。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	closeOnError := func(err error) (*Store, error) {
		_ = db.Close()
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return closeOnError(fmt.Errorf("store: ping database %q: %w", dbPath, err))
	}

	// 连接级 PRAGMA 显式执行一遍（docs/queue-and-recovery.md「SQLite 要求」）。
	// DSN 中的同名 _pragma 参数保证连接池重建连接时这些设置同样生效：
	// PRAGMA 是连接级设置，不会随数据库文件持久化。
	for _, pragma := range []string{
		"PRAGMA foreign_keys = ON",
		fmt.Sprintf("PRAGMA busy_timeout = %d", cfg.DBBusyTimeoutMS),
	} {
		if _, err := db.ExecContext(ctx, pragma); err != nil {
			return closeOnError(fmt.Errorf("store: apply connection pragma: %w", err))
		}
	}

	// 连接级 PRAGMA 已写入 DSN，这里以查询结果为准做一次落实校验：
	// 未生效时宁可启动失败，也不要带着关闭的外键跑业务。
	var foreignKeys int
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		return closeOnError(fmt.Errorf("store: read PRAGMA foreign_keys: %w", err))
	}
	if foreignKeys != 1 {
		return closeOnError(errors.New("store: PRAGMA foreign_keys did not take effect"))
	}

	var busyTimeout int
	if err := db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		return closeOnError(fmt.Errorf("store: read PRAGMA busy_timeout: %w", err))
	}
	if busyTimeout != cfg.DBBusyTimeoutMS {
		return closeOnError(fmt.Errorf("store: PRAGMA busy_timeout is %d, want %d", busyTimeout, cfg.DBBusyTimeoutMS))
	}

	if cfg.DBWALEnabled {
		var mode string
		if err := db.QueryRowContext(ctx, "PRAGMA journal_mode = WAL").Scan(&mode); err != nil {
			return closeOnError(fmt.Errorf("store: enable WAL: %w", err))
		}
		if !strings.EqualFold(mode, "wal") {
			return closeOnError(fmt.Errorf("store: WAL requested but journal_mode is %q", mode))
		}
	}

	// 数据库文件含业务与审计数据，按文档要求收紧到 0600（目录已在上面建成 0700）。
	if err := os.Chmod(dbPath, 0o600); err != nil {
		return closeOnError(fmt.Errorf("store: restrict database file permissions: %w", err))
	}

	return &Store{db: db, path: dbPath}, nil
}

// buildDSN 拼出 modernc.org/sqlite 的 file: DSN。
//
// foreign_keys 与 busy_timeout 是连接级设置（sqlite3 CLI 默认未开启），写进 DSN 才能
// 保证连接池里每条新连接都生效；journal_mode 是库级持久设置，只在 Open 里执行一次。
func buildDSN(dbPath string, busyTimeoutMS int) string {
	u := url.URL{Scheme: "file", Path: dbPath}
	query := url.Values{}
	query.Add(pragmaDSNKey, "foreign_keys(1)")
	query.Add(pragmaDSNKey, fmt.Sprintf("busy_timeout(%d)", busyTimeoutMS))
	u.RawQuery = query.Encode()
	return u.String()
}

// Ping 探活数据库连接。
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// DB 暴露底层句柄，供后续阶段的仓储代码使用。
func (s *Store) DB() *sql.DB { return s.db }

// Path 返回规范化后的数据库绝对路径（不含凭据，可安全写日志）。
func (s *Store) Path() string { return s.path }

// Close 关闭数据库连接。
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// CheckWritable 判定数据库是否可写并能通过快速完整性检查。
//
// 判定方法与 docs/observability.md 7.2 的 database 检查项一致：能开启写事务
// （BEGIN IMMEDIATE 后回滚）且 PRAGMA quick_check 返回 ok。
func (s *Store) CheckWritable(ctx context.Context) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("store: acquire connection: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("store: begin immediate: %w", err)
	}
	// 拿不到写锁说明数据库当前不可写；无论后续是否继续检查都必须先回滚，
	// 否则连接会带着未结束的事务回到池里。回滚不跟随请求取消，避免留下悬挂事务。
	if _, err := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK"); err != nil {
		return fmt.Errorf("store: rollback write probe: %w", err)
	}

	var result string
	if err := conn.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result); err != nil {
		return fmt.Errorf("store: quick_check: %w", err)
	}
	if !strings.EqualFold(result, "ok") {
		return fmt.Errorf("store: quick_check reported %q", result)
	}
	return nil
}
