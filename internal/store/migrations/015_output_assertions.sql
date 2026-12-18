-- Output assertions (0.4.0): a job may require its output to contain a
-- pattern to succeed, or fail when the output matches another one (RE2
-- regular expressions, empty: no rule). A run failed by a rule says why.
ALTER TABLE jobs ADD COLUMN output_success_pattern TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN output_failure_pattern TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN failure_reason TEXT NOT NULL DEFAULT '';
