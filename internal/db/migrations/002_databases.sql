ALTER TABLE users ADD COLUMN max_databases INTEGER NOT NULL DEFAULT 1;
ALTER TABLE users ADD COLUMN db_password_enc TEXT NOT NULL DEFAULT '';

CREATE TABLE databases (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    label TEXT NOT NULL,
    db_name TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE (user_id, label)
);

CREATE INDEX idx_databases_user_id ON databases(user_id);
