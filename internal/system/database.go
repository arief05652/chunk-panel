package system

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/arief05652/chunk-panel/internal/validate"
)

// DBUsername mengembalikan nama akun MariaDB milik user panel.
func DBUsername(username string) string {
	return "cp_" + username
}

// DBName mengembalikan nama database user panel.
func DBName(username, label string) string {
	return "cp_" + username + "_" + label
}

func validDBPassword(password string) bool {
	if len(password) < 12 || len(password) > 128 {
		return false
	}
	return !strings.ContainsAny(password, "'\\\x00\r\n")
}

func quoteIdent(s string) string {
	return "`" + strings.ReplaceAll(s, "`", "``") + "`"
}

func quoteSQLString(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, "\\", "\\\\"), "'", "''") + "'"
}

func (m *Manager) runMariaDB(ctx context.Context, sql string) error {
	sr, ok := m.runner.(SQLRunner)
	if !ok {
		return errors.New("runner tidak mendukung SQL stdin")
	}
	if _, err := sr.RunSQL(ctx, "mariadb", sql, "--batch", "--skip-column-names"); err != nil {
		return fmt.Errorf("mariadb: %w", err)
	}
	return nil
}

// EnsureDatabaseUser membuat atau memperbarui akun MariaDB user.
func (m *Manager) EnsureDatabaseUser(ctx context.Context, username, password string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if !validDBPassword(password) {
		return errors.New("password database tidak valid")
	}
	account := quoteSQLString(DBUsername(username))
	sql := fmt.Sprintf("CREATE USER IF NOT EXISTS %s@'localhost' IDENTIFIED BY %s;\nALTER USER %s@'localhost' IDENTIFIED BY %s;\nFLUSH PRIVILEGES;\n",
		account, quoteSQLString(password), account, quoteSQLString(password))
	return m.runMariaDB(ctx, sql)
}

// SetDatabasePassword mengganti password akun MariaDB user.
func (m *Manager) SetDatabasePassword(ctx context.Context, username, password string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if !validDBPassword(password) {
		return errors.New("password database tidak valid")
	}
	account := quoteSQLString(DBUsername(username))
	sql := fmt.Sprintf("ALTER USER %s@'localhost' IDENTIFIED BY %s;\nFLUSH PRIVILEGES;\n", account, quoteSQLString(password))
	return m.runMariaDB(ctx, sql)
}

// CreateDatabase membuat database user dan grant hanya ke database tersebut.
func (m *Manager) CreateDatabase(ctx context.Context, username, label, password string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if err := validate.DatabaseLabel(label); err != nil {
		return err
	}
	if err := m.EnsureDatabaseUser(ctx, username, password); err != nil {
		return err
	}
	account := quoteSQLString(DBUsername(username))
	db := quoteIdent(DBName(username, label))
	sql := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS %s CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\nGRANT ALL PRIVILEGES ON %s.* TO %s@'localhost';\nFLUSH PRIVILEGES;\n",
		db, db, account)
	return m.runMariaDB(ctx, sql)
}

// DropDatabaseUser menghapus akun MariaDB milik user panel.
func (m *Manager) DropDatabaseUser(ctx context.Context, username string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	account := quoteSQLString(DBUsername(username))
	sql := fmt.Sprintf("DROP USER IF EXISTS %s@'localhost';\nFLUSH PRIVILEGES;\n", account)
	return m.runMariaDB(ctx, sql)
}

// DatabaseUsage menghitung total ukuran database cp_<username>_* dalam byte.
func (m *Manager) DatabaseUsage(ctx context.Context, username string) (int64, error) {
	if err := validate.Username(username); err != nil {
		return 0, err
	}
	sr, ok := m.runner.(SQLRunner)
	if !ok {
		return 0, errors.New("runner tidak mendukung SQL stdin")
	}
	sql := "SELECT table_schema, COALESCE(SUM(data_length + index_length), 0) FROM information_schema.TABLES GROUP BY table_schema;\n"
	out, err := sr.RunSQL(ctx, "mariadb", sql, "--batch", "--skip-column-names")
	if err != nil {
		return 0, fmt.Errorf("mariadb: %w", err)
	}
	prefix := "cp_" + username + "_"
	var total int64
	for _, line := range strings.Split(out, "\n") {
		fields := strings.SplitN(strings.TrimSpace(line), "\t", 2)
		if len(fields) != 2 || !strings.HasPrefix(fields[0], prefix) {
			continue
		}
		size, err := strconv.ParseInt(strings.TrimSpace(fields[1]), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("ukuran database %s tidak valid: %w", fields[0], err)
		}
		total += size
	}
	return total, nil
}

// DropDatabase menghapus database user.
func (m *Manager) DropDatabase(ctx context.Context, username, label string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if err := validate.DatabaseLabel(label); err != nil {
		return err
	}
	db := quoteIdent(DBName(username, label))
	sql := fmt.Sprintf("DROP DATABASE IF EXISTS %s;\nFLUSH PRIVILEGES;\n", db)
	return m.runMariaDB(ctx, sql)
}

// DropAllUserDatabases menghapus semua database MariaDB dengan prefix cp_<username>_.
func (m *Manager) DropAllUserDatabases(ctx context.Context, username string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	sr, ok := m.runner.(SQLRunner)
	if !ok {
		return errors.New("runner tidak mendukung SQL stdin")
	}
	out, err := sr.RunSQL(ctx, "mariadb", "SHOW DATABASES;\n", "--batch", "--skip-column-names")
	if err != nil {
		return fmt.Errorf("mariadb: %w", err)
	}
	prefix := "cp_" + username + "_"
	var sql strings.Builder
	for _, line := range strings.Split(out, "\n") {
		name := strings.TrimSpace(line)
		if !strings.HasPrefix(name, prefix) || strings.ContainsAny(name, "`\x00\r\n") {
			continue
		}
		fmt.Fprintf(&sql, "DROP DATABASE IF EXISTS %s;\n", quoteIdent(name))
	}
	if sql.Len() == 0 {
		return nil
	}
	sql.WriteString("FLUSH PRIVILEGES;\n")
	return m.runMariaDB(ctx, sql.String())
}
