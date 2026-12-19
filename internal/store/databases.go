package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

type Database struct {
	ID        int64
	UserID    int64
	Label     string
	DBName    string
	CreatedAt string
}

const databaseColumns = `id, user_id, label, db_name, created_at`

func scanDatabase(row rowScanner) (Database, error) {
	var d Database
	err := row.Scan(&d.ID, &d.UserID, &d.Label, &d.DBName, &d.CreatedAt)
	return d, err
}

func (s *Store) CreateDatabase(ctx context.Context, userID int64, label, dbName string) (Database, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO databases (user_id, label, db_name) VALUES (?, ?, ?)`,
		userID, label, dbName,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return Database{}, ErrConflict
		}
		return Database{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Database{}, err
	}
	return scanDatabase(s.db.QueryRowContext(ctx,
		`SELECT `+databaseColumns+` FROM databases WHERE id = ?`, id))
}

func (s *Store) ListDatabasesByUser(ctx context.Context, userID int64) ([]Database, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+databaseColumns+` FROM databases WHERE user_id = ? ORDER BY label`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var dbs []Database
	for rows.Next() {
		d, err := scanDatabase(rows)
		if err != nil {
			return nil, err
		}
		dbs = append(dbs, d)
	}
	return dbs, rows.Err()
}

func (s *Store) DatabaseByIDForUser(ctx context.Context, id, userID int64) (Database, error) {
	d, err := scanDatabase(s.db.QueryRowContext(ctx,
		`SELECT `+databaseColumns+` FROM databases WHERE id = ? AND user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Database{}, ErrNotFound
	}
	return d, err
}

func (s *Store) DeleteDatabase(ctx context.Context, id, userID int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM databases WHERE id = ? AND user_id = ?`, id, userID)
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

func (s *Store) CountDatabasesByUser(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM databases WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}
