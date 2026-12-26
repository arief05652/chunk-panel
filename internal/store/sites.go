package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

type Site struct {
	ID               int64
	UserID           int64
	Label            string
	Type             string
	DocRoot          string
	PHPVersion       string
	Framework        string
	QueueEnabled     bool
	SchedulerEnabled bool
	Enabled          bool
	CreatedAt        string
	Username         string
	OwnerDisabled    bool
}

const siteColumns = `s.id, s.user_id, s.label, s.type, s.doc_root, s.php_version, s.framework, s.queue_enabled, s.scheduler_enabled, s.enabled, s.created_at`

func scanSite(row rowScanner) (Site, error) {
	var site Site
	var queueEnabled, schedulerEnabled, enabled int
	err := row.Scan(&site.ID, &site.UserID, &site.Label, &site.Type, &site.DocRoot, &site.PHPVersion, &site.Framework, &queueEnabled, &schedulerEnabled, &enabled, &site.CreatedAt)
	site.QueueEnabled = queueEnabled != 0
	site.SchedulerEnabled = schedulerEnabled != 0
	site.Enabled = enabled != 0
	return site, err
}

func (s *Store) CreateSite(ctx context.Context, userID int64, label, siteType, docRoot string) (Site, error) {
	return s.CreateSiteWithPHP(ctx, userID, label, siteType, docRoot, "")
}

func (s *Store) CreateSiteWithPHP(ctx context.Context, userID int64, label, siteType, docRoot, phpVersion string) (Site, error) {
	return s.CreateSiteWithOptions(ctx, userID, label, siteType, docRoot, phpVersion, siteType)
}

func (s *Store) CreateSiteWithOptions(ctx context.Context, userID int64, label, siteType, docRoot, phpVersion, framework string) (Site, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO sites (user_id, label, type, doc_root, php_version, framework) VALUES (?, ?, ?, ?, ?, ?)`,
		userID, label, siteType, docRoot, phpVersion, framework,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return Site{}, ErrConflict
		}
		return Site{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Site{}, err
	}
	return scanSite(s.db.QueryRowContext(ctx,
		`SELECT `+siteColumns+` FROM sites s WHERE s.id = ?`, id))
}

func (s *Store) ListSitesByUser(ctx context.Context, userID int64) ([]Site, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+siteColumns+` FROM sites s WHERE s.user_id = ? ORDER BY s.label`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sites []Site
	for rows.Next() {
		site, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		sites = append(sites, site)
	}
	return sites, rows.Err()
}

// ListAllSites mengembalikan seluruh situs/aplikasi semua user untuk monitoring admin.
func (s *Store) ListAllSites(ctx context.Context) ([]Site, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.user_id, s.label, s.type, s.doc_root, s.php_version, s.framework, s.queue_enabled, s.scheduler_enabled, s.enabled, s.created_at, u.username, u.disabled
		FROM sites s
		JOIN users u ON u.id = s.user_id
		ORDER BY u.username, s.label`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sites []Site
	for rows.Next() {
		var site Site
		var disabled, queueEnabled, schedulerEnabled, enabled int
		if err := rows.Scan(&site.ID, &site.UserID, &site.Label, &site.Type, &site.DocRoot, &site.PHPVersion, &site.Framework, &queueEnabled, &schedulerEnabled, &enabled, &site.CreatedAt, &site.Username, &disabled); err != nil {
			return nil, err
		}
		site.OwnerDisabled = disabled != 0
		site.QueueEnabled = queueEnabled != 0
		site.SchedulerEnabled = schedulerEnabled != 0
		site.Enabled = enabled != 0
		sites = append(sites, site)
	}
	return sites, rows.Err()
}

func (s *Store) SiteByIDForUser(ctx context.Context, id, userID int64) (Site, error) {
	site, err := scanSite(s.db.QueryRowContext(ctx,
		`SELECT `+siteColumns+` FROM sites s WHERE s.id = ? AND s.user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrNotFound
	}
	return site, err
}

func (s *Store) SiteByLabel(ctx context.Context, label string) (Site, error) {
	var site Site
	var disabled, enabled int
	var queueEnabled, schedulerEnabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.user_id, s.label, s.type, s.doc_root, s.php_version, s.framework, s.queue_enabled, s.scheduler_enabled, s.enabled, s.created_at, u.username, u.disabled
		FROM sites s
		JOIN users u ON u.id = s.user_id
		WHERE s.label = ?`, label,
	).Scan(&site.ID, &site.UserID, &site.Label, &site.Type, &site.DocRoot, &site.PHPVersion, &site.Framework, &queueEnabled, &schedulerEnabled, &enabled, &site.CreatedAt, &site.Username, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrNotFound
	}
	if err != nil {
		return Site{}, err
	}
	site.OwnerDisabled = disabled != 0
	site.QueueEnabled = queueEnabled != 0
	site.SchedulerEnabled = schedulerEnabled != 0
	site.Enabled = enabled != 0
	return site, nil
}

// RenameSiteLabel mengganti label subdomain, doc_root, dan workdir app bila diisi.
func (s *Store) RenameSiteLabel(ctx context.Context, siteID int64, newLabel, newDocRoot, newWorkdir string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE sites SET label = ?, doc_root = ? WHERE id = ?`, newLabel, newDocRoot, siteID)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return ErrConflict
		}
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if newWorkdir != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE apps SET workdir = ? WHERE site_id = ?`, newWorkdir, siteID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteSite(ctx context.Context, id, userID int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sites WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CountSitesByUser(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sites WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

func (s *Store) CountSitesByUserAndType(ctx context.Context, userID int64, siteType string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sites WHERE user_id = ? AND type = ?`, userID, siteType).Scan(&n)
	return n, err
}

// SetSiteEnabled mengaktifkan atau menghentikan akses web satu situs.
func (s *Store) SetSiteEnabled(ctx context.Context, id, userID int64, enabled bool) error {
	value := 0
	if enabled {
		value = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET enabled = ? WHERE id = ? AND user_id = ?`, value, id, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateSiteServices menyimpan status queue worker dan scheduler situs.
func (s *Store) UpdateSiteServices(ctx context.Context, id, userID int64, queue, scheduler bool) error {
	q, sch := 0, 0
	if queue {
		q = 1
	}
	if scheduler {
		sch = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE sites SET queue_enabled = ?, scheduler_enabled = ? WHERE id = ? AND user_id = ?`,
		q, sch, id, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
