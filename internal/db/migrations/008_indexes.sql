-- Lookups by project name happen on every device save and for every row of
-- a device import, and the attempt history of an outbox message is read by
-- the log page. Both used full table scans; index them.
CREATE INDEX IF NOT EXISTS idx_projects_name ON projects(name);
CREATE INDEX IF NOT EXISTS idx_attempts_outbox ON notification_attempts(outbox_id);
