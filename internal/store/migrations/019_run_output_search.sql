-- Search in run output (0.4.0): a full-text index over the first 64 KB of
-- each run's output, kept in step with the runs table by triggers. The
-- runs already stored are indexed here.
CREATE VIRTUAL TABLE run_output_fts USING fts5(output, content='runs', content_rowid='id', tokenize='unicode61');

CREATE TRIGGER runs_fts_insert AFTER INSERT ON runs WHEN new.output != '' BEGIN
    INSERT INTO run_output_fts (rowid, output) VALUES (new.id, substr(new.output, 1, 65536));
END;

CREATE TRIGGER runs_fts_delete AFTER DELETE ON runs WHEN old.output != '' BEGIN
    INSERT INTO run_output_fts (run_output_fts, rowid, output) VALUES ('delete', old.id, substr(old.output, 1, 65536));
END;

CREATE TRIGGER runs_fts_update AFTER UPDATE OF output ON runs WHEN old.output IS NOT new.output BEGIN
    INSERT INTO run_output_fts (run_output_fts, rowid, output)
        SELECT 'delete', old.id, substr(old.output, 1, 65536) WHERE old.output != '';
    INSERT INTO run_output_fts (rowid, output)
        SELECT new.id, substr(new.output, 1, 65536) WHERE new.output != '';
END;

INSERT INTO run_output_fts (rowid, output) SELECT id, substr(output, 1, 65536) FROM runs WHERE output != '';
