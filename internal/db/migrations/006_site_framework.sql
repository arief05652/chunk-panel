ALTER TABLE sites ADD COLUMN framework TEXT NOT NULL DEFAULT '';
ALTER TABLE sites ADD COLUMN queue_enabled INTEGER NOT NULL DEFAULT 0 CHECK (queue_enabled IN (0, 1));
ALTER TABLE sites ADD COLUMN scheduler_enabled INTEGER NOT NULL DEFAULT 0 CHECK (scheduler_enabled IN (0, 1));
