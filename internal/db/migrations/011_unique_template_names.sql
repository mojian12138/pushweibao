-- Template names are shown in the strategy picker, so two templates must not
-- share a name. The application checks before writing, but the check and the
-- insert are separate statements; the unique index is what makes the rule
-- hold under concurrent requests. The collation matches the application's
-- case-insensitive comparison. Duplicate names already present in an older
-- database are renamed by prepareTemplateNames before this runs.
CREATE UNIQUE INDEX IF NOT EXISTS idx_push_templates_name_nocase
ON push_templates(name COLLATE NOCASE);
