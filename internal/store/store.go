package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
)

type Store struct {
	db *sql.DB
}

func New(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

type User struct {
	ID               int64
	Username         string
	PasswordHash     string
	Role             string
	Disabled         bool
	RAMMB            int
	CPUPercent       int
	DiskMB           int
	MaxDatabases     int
	MaxSubdomains    int
	MaxTasks         int
	BandwidthLimitMB int
	DBPasswordEnc    string
	CreatedAt        string
}

const userColumns = `id, username, password_hash, role, disabled, ram_mb, cpu_percent, disk_mb, max_databases, max_subdomains, max_tasks, bandwidth_limit_mb, db_password_enc, created_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(row rowScanner) (User, error) {
	var u User
	var disabled int
	if err := row.Scan(
		&u.ID, &u.Username, &u.PasswordHash, &u.Role, &disabled,
		&u.RAMMB, &u.CPUPercent, &u.DiskMB, &u.MaxDatabases, &u.MaxSubdomains, &u.MaxTasks, &u.BandwidthLimitMB, &u.DBPasswordEnc, &u.CreatedAt,
	); err != nil {
		return User{}, err
	}
	u.Disabled = disabled != 0
	return u, nil
}

func (s *Store) CreateUser(ctx context.Context, username, passwordHash, role string) (User, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users (username, password_hash, role) VALUES (?, ?, ?)`,
		username, passwordHash, role,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return User{}, ErrConflict
		}
		return User{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, err
	}
	return s.UserByID(ctx, id)
}

func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) UserByUsername(ctx context.Context, username string) (User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE username = ?`, username))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

func (s *Store) DeleteUser(ctx context.Context, username string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM users WHERE username = ?`, username)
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

func (s *Store) UpdatePassword(ctx context.Context, username, passwordHash string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, updated_at = datetime('now') WHERE username = ?`,
		passwordHash, username,
	)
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

func (s *Store) UpdateLimits(ctx context.Context, username string, ramMB, cpuPercent, diskMB, maxDatabases, maxSubdomains, maxTasks, bandwidthLimitMB int) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET ram_mb = ?, cpu_percent = ?, disk_mb = ?, max_databases = ?, max_subdomains = ?, max_tasks = ?, bandwidth_limit_mb = ?, updated_at = datetime('now') WHERE username = ?`,
		ramMB, cpuPercent, diskMB, maxDatabases, maxSubdomains, maxTasks, bandwidthLimitMB, username,
	)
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

func (s *Store) SetDisabled(ctx context.Context, username string, disabled bool) error {
	value := 0
	if disabled {
		value = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET disabled = ?, updated_at = datetime('now') WHERE username = ?`,
		value, username,
	)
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

func (s *Store) SetDBPassword(ctx context.Context, username, encrypted string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET db_password_enc = ?, updated_at = datetime('now') WHERE username = ?`,
		encrypted, username,
	)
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

func (s *Store) DeleteSessionsForUser(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

type Session struct {
	TokenHash string
	UserID    int64
	CSRF      string
	IP        string
	UserAgent string
	LastSeen  time.Time
	CreatedAt string
	ExpiresAt time.Time
}

type ActiveSession struct {
	TokenHash string
	UserID    int64
	Username  string
	Role      string
	IP        string
	UserAgent string
	LastSeen  time.Time
	CreatedAt string
	ExpiresAt time.Time
}

// CreateSession menyimpan sesi baru. Satu user boleh punya beberapa sesi aktif.
func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, csrf string, expires time.Time, ip, userAgent string) error {
	now := time.Now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at, ip, user_agent, last_seen) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		tokenHash, userID, csrf, expires.Unix(), ip, userAgent, now,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func scanActiveSession(row rowScanner) (ActiveSession, error) {
	var sess ActiveSession
	var expires, lastSeen int64
	if err := row.Scan(&sess.TokenHash, &sess.UserID, &sess.Username, &sess.Role, &sess.IP, &sess.UserAgent, &sess.CreatedAt, &expires, &lastSeen); err != nil {
		return ActiveSession{}, err
	}
	sess.ExpiresAt = time.Unix(expires, 0)
	if lastSeen > 0 {
		sess.LastSeen = time.Unix(lastSeen, 0)
	}
	return sess, nil
}

func (s *Store) ActiveSessionByUser(ctx context.Context, userID int64, now time.Time) (ActiveSession, error) {
	sess, err := scanActiveSession(s.db.QueryRowContext(ctx, `
		SELECT s.token_hash, s.user_id, u.username, u.role, s.ip, s.user_agent, s.created_at, s.expires_at, s.last_seen
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.user_id = ? AND s.expires_at > ?
		ORDER BY s.created_at DESC, s.rowid DESC
		LIMIT 1`, userID, now.Unix()))
	if errors.Is(err, sql.ErrNoRows) {
		return ActiveSession{}, ErrNotFound
	}
	return sess, err
}

func (s *Store) ListActiveSessions(ctx context.Context, now time.Time) ([]ActiveSession, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.token_hash, s.user_id, u.username, u.role, s.ip, s.user_agent, s.created_at, s.expires_at, s.last_seen
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.expires_at > ?
		ORDER BY u.username, s.created_at DESC, s.rowid DESC`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActiveSession
	for rows.Next() {
		sess, err := scanActiveSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *Store) TouchSession(ctx context.Context, tokenHash string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen = ? WHERE token_hash = ?`, now.Unix(), tokenHash)
	return err
}

func (s *Store) DeleteSessionByUserID(ctx context.Context, userID int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) SessionUser(ctx context.Context, tokenHash string, now time.Time) (User, Session, error) {
	var sess Session
	var expires int64
	var u User
	var disabled int
	var lastSeen int64
	err := s.db.QueryRowContext(ctx, `
		SELECT s.token_hash, s.user_id, s.csrf_token, s.expires_at, s.ip, s.user_agent, s.last_seen, s.created_at,
		       u.id, u.username, u.password_hash, u.role, u.disabled,
		       u.ram_mb, u.cpu_percent, u.disk_mb, u.max_databases, u.max_subdomains, u.max_tasks, u.bandwidth_limit_mb, u.db_password_enc, u.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?`, tokenHash,
	).Scan(
		&sess.TokenHash, &sess.UserID, &sess.CSRF, &expires, &sess.IP, &sess.UserAgent, &lastSeen, &sess.CreatedAt,
		&u.ID, &u.Username, &u.PasswordHash, &u.Role, &disabled,
		&u.RAMMB, &u.CPUPercent, &u.DiskMB, &u.MaxDatabases, &u.MaxSubdomains, &u.MaxTasks, &u.BandwidthLimitMB, &u.DBPasswordEnc, &u.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, Session{}, ErrNotFound
	}
	if err != nil {
		return User{}, Session{}, err
	}
	u.Disabled = disabled != 0
	sess.ExpiresAt = time.Unix(expires, 0)
	if lastSeen > 0 {
		sess.LastSeen = time.Unix(lastSeen, 0)
	}
	if !sess.ExpiresAt.After(now) {
		_ = s.DeleteSession(ctx, tokenHash)
		return User{}, Session{}, ErrNotFound
	}
	return u, sess, nil
}

// BandwidthUsage adalah total byte masuk dan keluar yang dilayani untuk situs/app user.
type BandwidthUsage struct {
	BytesIn  int64
	BytesOut int64
}

func (s *Store) AddBandwidthUsage(ctx context.Context, userID, bytesIn, bytesOut int64) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO bandwidth_usage (user_id, bytes_in, bytes_out) VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET bytes_in = bytes_in + excluded.bytes_in, bytes_out = bytes_out + excluded.bytes_out`,
		userID, bytesIn, bytesOut)
	return err
}

func (s *Store) ListBandwidthUsage(ctx context.Context) (map[int64]BandwidthUsage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, bytes_in, bytes_out FROM bandwidth_usage`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]BandwidthUsage{}
	for rows.Next() {
		var userID int64
		var usage BandwidthUsage
		if err := rows.Scan(&userID, &usage.BytesIn, &usage.BytesOut); err != nil {
			return nil, err
		}
		out[userID] = usage
	}
	return out, rows.Err()
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}
