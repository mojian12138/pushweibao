-- Project names are how imports and the device form find an existing
-- project. Two projects whose names differ only in case or surrounding
-- whitespace made that lookup ambiguous, so keep one canonical name.
-- Duplicate rows from older databases are renamed before this index is
-- created by prepareProjectNames.
CREATE UNIQUE INDEX IF NOT EXISTS idx_projects_name_nocase ON projects(lower(trim(name)));
