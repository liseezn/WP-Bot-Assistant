package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// BackupTo 用 SQLite 在线备份把当前数据库写成一致性快照（VACUUM INTO）。
//
// 约束（docs/deployment.md「备份与恢复」）：
//   - 只接受绝对路径，目标文件必须不存在，避免覆盖已有备份；
//   - 父目录必须存在且是目录；
//   - 快照完成后把文件权限收紧为 0600，与数据库文件一致。
//
// 返回快照文件大小（字节）。错误信息只包含路径与原因，不含数据库内容。
func (s *Store) BackupTo(ctx context.Context, target string) (int64, error) {
	if target == "" {
		return 0, errors.New("store: backup target is required")
	}
	if !filepath.IsAbs(target) {
		return 0, errors.New("store: backup target must be an absolute path")
	}
	if _, err := os.Stat(target); err == nil {
		return 0, fmt.Errorf("store: backup target %q already exists", target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Errorf("store: cannot stat backup target: %w", err)
	}

	parent := filepath.Dir(target)
	parentInfo, err := os.Stat(parent)
	if err != nil {
		return 0, fmt.Errorf("store: backup directory %q is not accessible: %w", parent, err)
	}
	if !parentInfo.IsDir() {
		return 0, fmt.Errorf("store: backup directory %q is not a directory", parent)
	}

	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", target); err != nil {
		return 0, fmt.Errorf("store: backup failed: %w", err)
	}
	if err := os.Chmod(target, 0o600); err != nil {
		// 权限没收紧就当作失败：备份文件包含站点凭据密文与审计记录。
		_ = os.Remove(target)
		return 0, fmt.Errorf("store: cannot restrict backup permissions: %w", err)
	}

	info, err := os.Stat(target)
	if err != nil {
		return 0, fmt.Errorf("store: cannot stat backup file: %w", err)
	}
	return info.Size(), nil
}
