-- How many hosts an enrollment token may register: 0 for no limit (the
-- tokens created before this column existed keep that behaviour).
ALTER TABLE enrollment_tokens ADD COLUMN max_uses INTEGER NOT NULL DEFAULT 0;
