package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// siteColumns 是 sites 表的读取列列表（带 s 别名，供 JOIN 查询复用）。
const siteColumns = `s.id, s.url, s.name, s.credential_ref, s.wp_version, s.plugin_version,
	s.api_version, s.timezone, s.note, s.route_secret, s.status, s.last_checked_at, s.last_error_code,
	s.created_at, s.updated_at`

// membershipColumns 是 site_memberships 表的读取列列表。
const membershipColumns = `site_id, user_id, role, capabilities_json, created_at, updated_at`

// rowScanner 抽象 *sql.Row 与 *sql.Rows 的单行读取能力。
type rowScanner interface {
	Scan(dest ...any) error
}

// CreateSite 新建站点。
//
// Status 为空时默认 pending（Phase 2 站点先登记、后验证）；
// CredentialRef 允许为空：凭据在站点验证通过后才写入，且只保存引用不保存明文。
func (s *Store) CreateSite(ctx context.Context, in CreateSiteInput) (Site, error) {
	status := in.Status
	if status == "" {
		status = SiteStatusPending
	}
	now := nowTimestamp()

	result, err := s.db.ExecContext(ctx,
		`INSERT INTO sites (url, name, note, route_secret, credential_ref, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		in.URL, in.Name, in.Note, in.RouteSecret, in.CredentialRef, status, now, now,
	)
	if err != nil {
		return Site{}, fmt.Errorf("store: create site: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return Site{}, fmt.Errorf("store: create site: %w", err)
	}

	site, err := s.siteByID(ctx, id)
	if err != nil {
		return Site{}, fmt.Errorf("store: create site: %w", err)
	}
	return site, nil
}

// GetSite 按内部主键读取站点。
func (s *Store) GetSite(ctx context.Context, id int64) (Site, error) {
	site, err := s.siteByID(ctx, id)
	if err != nil {
		return Site{}, fmt.Errorf("store: get site: %w", err)
	}
	return site, nil
}

// ListSitesForUser 返回用户通过 site_memberships 关联、且未停用的站点，按 sites.id 升序。
//
// disabled 站点不参与业务（健康检查、任务、只读查询都不应选中），因此直接在仓储层过滤。
// 没有结果时返回非 nil 空切片，调用方可直接 range。
func (s *Store) ListSitesForUser(ctx context.Context, userID int64) ([]Site, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+siteColumns+`
		   FROM sites AS s
		   JOIN site_memberships AS m ON m.site_id = s.id
		  WHERE m.user_id = ? AND s.status <> ?
		  ORDER BY s.id`,
		userID, SiteStatusDisabled,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list sites for user: %w", err)
	}
	defer rows.Close()

	sites := make([]Site, 0)
	for rows.Next() {
		site, err := scanSite(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list sites for user: %w", err)
		}
		sites = append(sites, site)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list sites for user: %w", err)
	}
	return sites, nil
}

// ListMembershipsForSite 返回某站点的全部成员（用于管理台/CLI 授权查看）。
func (s *Store) ListMembershipsForSite(ctx context.Context, siteID int64) ([]Membership, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+membershipColumns+` FROM site_memberships WHERE site_id = ? ORDER BY user_id`, siteID)
	if err != nil {
		return nil, fmt.Errorf("store: list memberships for site: %w", err)
	}
	defer rows.Close()
	memberships := make([]Membership, 0)
	for rows.Next() {
		var membership Membership
		if err := rows.Scan(&membership.SiteID, &membership.UserID, &membership.Role,
			&membership.CapabilitiesJSON, &membership.CreatedAt, &membership.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: scan membership: %w", err)
		}
		memberships = append(memberships, membership)
	}
	return memberships, rows.Err()
}

// UpsertMembership 写入或更新用户在某站点上的角色。
//
// (site_id, user_id) 唯一：重复调用只更新 role 与 updated_at，不产生重复行；
// 已存在的 capabilities_json 快照保持不变（能力快照由站点验证流程刷新，不由授权改写）。
func (s *Store) UpsertMembership(ctx context.Context, siteID, userID int64, role string) error {
	now := nowTimestamp()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO site_memberships (site_id, user_id, role, capabilities_json, created_at, updated_at)
		 VALUES (?, ?, ?, '{}', ?, ?)
		 ON CONFLICT (site_id, user_id) DO UPDATE SET
		     role       = excluded.role,
		     updated_at = excluded.updated_at`,
		siteID, userID, role, now, now,
	)
	if err != nil {
		return fmt.Errorf("store: upsert membership: %w", err)
	}
	return nil
}

// ListMembershipsForUser 返回用户的全部站点成员关系，按 site_id 升序；空结果非 nil。
func (s *Store) ListMembershipsForUser(ctx context.Context, userID int64) ([]Membership, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+membershipColumns+`
		   FROM site_memberships
		  WHERE user_id = ?
		  ORDER BY site_id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list memberships for user: %w", err)
	}
	defer rows.Close()

	memberships := make([]Membership, 0)
	for rows.Next() {
		var membership Membership
		if err := rows.Scan(&membership.SiteID, &membership.UserID, &membership.Role,
			&membership.CapabilitiesJSON, &membership.CreatedAt, &membership.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: list memberships for user: %w", err)
		}
		memberships = append(memberships, membership)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list memberships for user: %w", err)
	}
	return memberships, nil
}

// MarkSiteChecked 写入一次站点健康检查的结果。
//
// Status / Timezone 为空时保持原值（避免一次不完整检查把站点状态或时区清空）；
// 版本号与错误码为空时写 NULL，表示本次检查未提供该信息。last_checked_at 与
// updated_at 每次检查都刷新，供排障判断「最近一次检查是什么时候」。
func (s *Store) MarkSiteChecked(ctx context.Context, in MarkSiteCheckedInput) error {
	now := nowTimestamp()
	result, err := s.db.ExecContext(ctx,
		`UPDATE sites
		    SET status          = COALESCE(NULLIF(?, ''), status),
		        wp_version      = ?,
		        plugin_version  = ?,
		        api_version     = ?,
		        timezone        = COALESCE(NULLIF(?, ''), timezone),
		        last_checked_at = ?,
		        last_error_code = ?,
		        updated_at      = ?
		  WHERE id = ?`,
		in.Status,
		nullableString(in.WPVersion),
		nullableString(in.PluginVersion),
		nullableString(in.APIVersion),
		in.Timezone,
		now,
		nullableString(in.ErrorCode),
		now,
		in.ID,
	)
	if err != nil {
		return fmt.Errorf("store: mark site checked: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: mark site checked: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("store: mark site checked: %w", sql.ErrNoRows)
	}
	return nil
}

// siteByID 读取单行站点，不做错误包装（由调用方补充操作上下文）。
func (s *Store) siteByID(ctx context.Context, id int64) (Site, error) {
	site, err := scanSite(s.db.QueryRowContext(ctx,
		`SELECT `+siteColumns+` FROM sites AS s WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrSiteNotFound
	}
	return site, err
}

// scanSite 把一行 sites 记录扫描为 Site，NULL 文本列映射为空字符串或 nil 指针。
func scanSite(scanner rowScanner) (Site, error) {
	var (
		site          Site
		wpVersion     sql.NullString
		pluginVersion sql.NullString
		apiVersion    sql.NullString
		lastCheckedAt sql.NullString
		lastErrorCode sql.NullString
	)
	err := scanner.Scan(
		&site.ID, &site.URL, &site.Name, &site.CredentialRef,
		&wpVersion, &pluginVersion, &apiVersion,
		&site.Timezone, &site.Note, &site.RouteSecret, &site.Status,
		&lastCheckedAt, &lastErrorCode,
		&site.CreatedAt, &site.UpdatedAt,
	)
	if err != nil {
		return Site{}, err
	}
	site.WPVersion = wpVersion.String
	site.PluginVersion = pluginVersion.String
	site.APIVersion = apiVersion.String
	site.LastCheckedAt = stringPtrOrNil(lastCheckedAt)
	site.LastErrorCode = stringPtrOrNil(lastErrorCode)
	return site, nil
}

// ListSites 返回全部站点（管理台列表用）；limit<=0 使用 200。
func (s *Store) ListSites(ctx context.Context, limit int) ([]Site, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, url, name, credential_ref, COALESCE(wp_version, ''), COALESCE(plugin_version, ''),
		        COALESCE(api_version, ''), COALESCE(timezone, ''), note, route_secret, status, last_checked_at, last_error_code,
		        created_at, updated_at
		   FROM sites ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list sites: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var sites []Site
	for rows.Next() {
		var site Site
		if err := rows.Scan(&site.ID, &site.URL, &site.Name, &site.CredentialRef,
			&site.WPVersion, &site.PluginVersion, &site.APIVersion, &site.Timezone, &site.Note, &site.RouteSecret,
			&site.Status, &site.LastCheckedAt, &site.LastErrorCode,
			&site.CreatedAt, &site.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: scan site: %w", err)
		}
		sites = append(sites, site)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate sites: %w", err)
	}
	return sites, nil
}

// ErrSiteNotFound 表示站点不存在。
var ErrSiteNotFound = errors.New("store: site not found")

// SetSiteStatus 更新站点状态（active/disabled），返回是否命中。
func (s *Store) SetSiteStatus(ctx context.Context, siteID int64, status string) error {
	switch status {
	case SiteStatusPending, SiteStatusActive, SiteStatusDisabled:
	default:
		return fmt.Errorf("store: invalid site status %q", status)
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE sites SET status = ?, updated_at = ? WHERE id = ?`, status, nowTimestamp(), siteID)
	if err != nil {
		return fmt.Errorf("store: update site status: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update site status: %w", err)
	}
	if affected == 0 {
		return ErrSiteNotFound
	}
	return nil
}

// ErrSiteInUse 表示站点仍有任务或确认记录，不能删除（防止授权/审计链断裂）。
var ErrSiteInUse = errors.New("store: site is in use by tasks or confirmations")

// UpdateSiteMeta 更新站点显示名与备注；返回 ErrSiteNotFound 当站点不存在。
func (s *Store) UpdateSiteMeta(ctx context.Context, siteID int64, name, note string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("store: site name must not be empty")
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE sites SET name = ?, note = ?, updated_at = ? WHERE id = ?`,
		name, note, nowTimestamp(), siteID)
	if err != nil {
		return fmt.Errorf("store: update site meta: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update site meta: %w", err)
	}
	if affected == 0 {
		return ErrSiteNotFound
	}
	return nil
}

// DeleteSite 删除站点；若仍有任务或确认记录则拒绝（FK RESTRICT）。
//
// site_memberships 级联删除；sessions/site_events/user_preferences/pairing_codes 的
// site_id 置空。审计记录里保留 site_id 快照，不受影响。
// DeleteSiteForce 删除站点并级联清理其任务、确认记录（成员与事件由外键 CASCADE 清理）。
//
// 用于站点已失效（例如 WordPress 返回 500）且用户希望重新接入的场景；
// 与 DeleteSite 的差别是允许存在历史任务/确认记录。
func (s *Store) DeleteSiteForce(ctx context.Context, siteID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: delete site force: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE site_id = ?`, siteID); err != nil {
		return fmt.Errorf("store: delete site force tasks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM confirmations WHERE site_id = ?`, siteID); err != nil {
		return fmt.Errorf("store: delete site force confirmations: %w", err)
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM sites WHERE id = ?`, siteID)
	if err != nil {
		return fmt.Errorf("store: delete site force: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete site force: %w", err)
	}
	if affected == 0 {
		return ErrSiteNotFound
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: delete site force commit: %w", err)
	}
	return nil
}

func (s *Store) DeleteSite(ctx context.Context, siteID int64) error {
	var tasks, confirmations int
	if err := s.db.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM tasks WHERE site_id = ?),
		        (SELECT COUNT(*) FROM confirmations WHERE site_id = ?)`,
		siteID, siteID).Scan(&tasks, &confirmations); err != nil {
		return fmt.Errorf("store: check site usage: %w", err)
	}
	if tasks > 0 || confirmations > 0 {
		return ErrSiteInUse
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM sites WHERE id = ?`, siteID)
	if err != nil {
		return fmt.Errorf("store: delete site: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete site: %w", err)
	}
	if affected == 0 {
		return ErrSiteNotFound
	}
	return nil
}

// DeleteMembership 撤销用户在某站点上的授权（管理台/CLI 用）。
func (s *Store) DeleteMembership(ctx context.Context, siteID, userID int64) error {
	if siteID <= 0 || userID <= 0 {
		return errors.New("store: delete membership requires site and user")
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM site_memberships WHERE site_id = ? AND user_id = ?`, siteID, userID); err != nil {
		return fmt.Errorf("store: delete membership: %w", err)
	}
	return nil
}
