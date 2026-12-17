package db

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

func Open(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("protect database permissions: %w", err)
	}
	database, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(DELETE)")
	if err != nil {
		return nil, err
	}
	database.SetMaxOpenConns(1)
	if err := guardSchemaVersion(database); err != nil {
		database.Close()
		return nil, err
	}
	if err := snapshotBeforeMigrations(database, path); err != nil {
		database.Close()
		return nil, err
	}
	if err := migrate(database); err != nil {
		database.Close()
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		database.Close()
		return nil, fmt.Errorf("protect database permissions: %w", err)
	}
	if err := backfillPushTokens(database); err != nil {
		database.Close()
		return nil, err
	}
	// A strategy that still carries the plain text of the first release is
	// moved to the styled preset, so that a program started on an existing
	// database sends styled messages without an edit of every strategy.
	if err := upgradeLegacyStrategies(database); err != nil {
		database.Close()
		return nil, err
	}
	return database, nil
}

// backfillPushTokens copies legacy PushPlus tokens into the push_tokens table
// and binds them to the accounts that used them. It runs on every start and is
// idempotent, so tokens configured by an older build are picked up as well.
func backfillPushTokens(database *sql.DB) error {
	statements := []string{
		// The legacy global token becomes a normal token, unless a token with
		// the same value already exists.
		`INSERT INTO push_tokens(name,kind,token_value,channel,template,enabled,note)
		 SELECT '默认令牌','user',value,'wechat','html',1,'由旧版全局 PushPlus Token 自动迁移'
		 FROM settings WHERE key='pushplus_token' AND value<>''
		 AND NOT EXISTS (SELECT 1 FROM push_tokens WHERE token_value=(SELECT value FROM settings WHERE key='pushplus_token'))`,
		`INSERT INTO push_tokens(name,kind,token_value,channel,template,enabled,note)
		 SELECT u.username||' 的令牌','user',u.pushplus_token,'wechat','html',1,'由旧版账号 Token 自动迁移'
		 FROM users u WHERE u.pushplus_token<>''
		 AND NOT EXISTS (SELECT 1 FROM push_tokens WHERE token_value=u.pushplus_token)`,
		`UPDATE users SET push_token_id=(SELECT t.id FROM push_tokens t WHERE t.token_value=users.pushplus_token AND t.kind='user')
		 WHERE pushplus_token<>'' AND push_token_id IS NULL`,
	}
	for _, statement := range statements {
		if _, err := database.Exec(statement); err != nil {
			return fmt.Errorf("backfill push tokens: %w", err)
		}
	}
	return nil
}

func migrate(database *sql.DB) error {
	if _, err := database.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		return err
	}
	// Migration 011 adds the case-insensitive unique index on template
	// names. A database built before the index could already hold duplicate
	// names (the check and the insert used to be separate statements), so
	// rename the later copies before the index is created instead of failing
	// the upgrade.
	if err := prepareTemplateNames(database); err != nil {
		return fmt.Errorf("prepare template names: %w", err)
	}
	if err := prepareProjectNames(database); err != nil {
		return fmt.Errorf("prepare project names: %w", err)
	}
	entries, err := migrationFiles()
	if err != nil {
		return err
	}
	for _, name := range entries {
		var exists int
		if err := database.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name=?`, filepath.Base(name)).Scan(&exists); err != nil {
			return err
		}
		if exists != 0 {
			continue
		}
		content, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		// Rebuilding a table that other tables point at needs foreign keys
		// off while the migration runs, otherwise dropping the old table
		// would cascade into the rows that point at it. SQLite only lets
		// the pragma change outside a transaction, so the migration marks
		// itself and the pragma is switched around the transaction.
		needsFKOff := strings.Contains(string(content), "-- migrate:foreign-keys-off")
		if needsFKOff {
			if _, err = database.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
				return err
			}
		}
		err = applyMigration(database, name, string(content))
		if needsFKOff {
			if _, e := database.Exec(`PRAGMA foreign_keys=ON`); e != nil && err == nil {
				err = fmt.Errorf("re-enable foreign keys after %s: %w", name, e)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// applyMigration runs one migration and records it in schema_migrations in
// the same transaction, so a failed file leaves neither half-applied schema
// nor a row claiming it ran.
func applyMigration(database *sql.DB, name, content string) error {
	tx, err := database.Begin()
	if err != nil {
		return err
	}
	for i, statement := range splitSQLStatements(content) {
		statement = strings.TrimSpace(statement)
		if statement == "" {
			continue
		}
		if _, err = tx.Exec(statement); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %s statement %d: %w", name, i+1, err)
		}
	}
	if _, err = tx.Exec(`INSERT INTO schema_migrations(name) VALUES(?)`, filepath.Base(name)); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("record migration %s: %w", name, err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s: %w", name, err)
	}
	return nil
}

func splitSQLStatements(source string) []string {
	statements := make([]string, 0)
	start := 0
	var quote byte
	lineComment, blockComment := false, false
	for i := 0; i < len(source); i++ {
		c := source[i]
		if lineComment {
			if c == '\n' {
				lineComment = false
			}
			continue
		}
		if blockComment {
			if c == '*' && i+1 < len(source) && source[i+1] == '/' {
				blockComment = false
				i++
			}
			continue
		}
		if quote != 0 {
			if c == quote {
				if i+1 < len(source) && source[i+1] == quote {
					i++
					continue
				}
				quote = 0
			} else if c == '\\' && i+1 < len(source) {
				i++
			}
			continue
		}
		if c == '-' && i+1 < len(source) && source[i+1] == '-' {
			lineComment = true
			i++
			continue
		}
		if c == '/' && i+1 < len(source) && source[i+1] == '*' {
			blockComment = true
			i++
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quote = c
			continue
		}
		if c == ';' {
			statements = append(statements, source[start:i])
			start = i + 1
		}
	}
	if tail := strings.TrimSpace(source[start:]); tail != "" {
		statements = append(statements, source[start:])
	}
	return statements
}

// prepareTemplateNames renames duplicate template names (case-insensitively)
// on a database that predates the unique index. It runs before the
// migrations, is a no-op when the table or the index is absent/present, and
// closes every rows handle before writing so the single SQLite connection
// does not deadlock.
func prepareTemplateNames(database *sql.DB) error {
	var tableCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='push_templates'`).Scan(&tableCount); err != nil {
		return err
	}
	if tableCount == 0 {
		return nil
	}
	var indexCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_push_templates_name_nocase'`).Scan(&indexCount); err != nil {
		return err
	}
	if indexCount > 0 {
		return nil
	}
	rows, err := database.Query(`SELECT id,name FROM push_templates ORDER BY lower(name),id`)
	if err != nil {
		return err
	}
	type namedID struct {
		id   int64
		name string
	}
	var all []namedID
	for rows.Next() {
		var row namedID
		if err = rows.Scan(&row.id, &row.name); err != nil {
			rows.Close()
			return err
		}
		all = append(all, row)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	used := map[string]bool{}
	for _, row := range all {
		used[strings.ToLower(strings.TrimSpace(row.name))] = true
	}
	seen := map[string]bool{}
	for _, row := range all {
		key := strings.ToLower(strings.TrimSpace(row.name))
		if !seen[key] {
			seen[key] = true
			continue
		}
		base := strings.TrimSpace(row.name)
		candidate := base + " 副本"
		for i := 2; used[strings.ToLower(candidate)]; i++ {
			candidate = fmt.Sprintf("%s 副本 %d", base, i)
		}
		used[strings.ToLower(candidate)] = true
		if _, err = database.Exec(`UPDATE push_templates SET name=? WHERE id=?`, candidate, row.id); err != nil {
			return err
		}
	}
	return nil
}

// migrationFiles lists the migration files embedded in this binary in the
// order they must be applied.
func migrationFiles() ([]string, error) {
	entries, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(entries)
	return entries, nil
}

// guardSchemaVersion refuses to open a database that was migrated by a newer
// release. Letting an older binary run against a newer schema can corrupt
// rows or silently ignore columns it does not know about.
func guardSchemaVersion(database *sql.DB) error {
	var tableCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&tableCount); err != nil {
		return err
	}
	if tableCount == 0 {
		return nil
	}
	entries, err := migrationFiles()
	if err != nil {
		return err
	}
	known := map[string]bool{}
	maxKnown := ""
	for _, name := range entries {
		base := filepath.Base(name)
		known[base] = true
		if base > maxKnown {
			maxKnown = base
		}
	}
	rows, err := database.Query(`SELECT name FROM schema_migrations ORDER BY name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	newer := []string{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return err
		}
		if !known[name] && name > maxKnown {
			newer = append(newer, name)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(newer) > 0 {
		return fmt.Errorf("数据库已由更新版本的程序迁移（发现未知迁移 %s，本程序最高支持 %s）；请升级程序后再启动，禁止降级运行", strings.Join(newer, "、"), maxKnown)
	}
	return nil
}

// snapshotBeforeMigrations copies an existing database with pending
// migrations to a 0600 SQLite file next to it. The copy is taken with VACUUM
// INTO, so it is consistent even when the source uses a journal. A brand-new
// database has nothing to protect and is skipped.
func snapshotBeforeMigrations(database *sql.DB, path string) error {
	entries, err := migrationFiles()
	if err != nil {
		return err
	}
	var tableCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tableCount); err != nil {
		return err
	}
	if tableCount == 0 {
		return nil
	}
	applied := map[string]bool{}
	if exists, err := tableExists(database, "schema_migrations"); err != nil {
		return err
	} else if exists {
		rows, err := database.Query(`SELECT name FROM schema_migrations`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			if err = rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			applied[name] = true
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	pending := false
	for _, name := range entries {
		if !applied[filepath.Base(name)] {
			pending = true
			break
		}
	}
	if !pending {
		return nil
	}
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	name := base + ".pre-migrate-" + time.Now().Format("20060102-150405") + ".bak"
	target := filepath.Join(dir, name)
	for i := 1; ; i++ {
		if _, statErr := os.Stat(target); os.IsNotExist(statErr) {
			break
		}
		target = filepath.Join(dir, fmt.Sprintf("%s.pre-migrate-%s-%d.bak", base, time.Now().Format("20060102-150405"), i))
	}
	if err := database.QueryRow(`SELECT 1`).Scan(new(int)); err != nil {
		return err
	}
	escaped := strings.ReplaceAll(target, "'", "''")
	if _, err := database.Exec(`VACUUM INTO '` + escaped + `'`); err != nil {
		return fmt.Errorf("pre-migration snapshot %s: %w", target, err)
	}
	if err := os.Chmod(target, 0600); err != nil {
		return fmt.Errorf("protect pre-migration snapshot: %w", err)
	}
	prunePreMigrationSnapshots(dir, base, 5)
	return nil
}

func tableExists(database *sql.DB, table string) (bool, error) {
	var n int
	err := database.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n)
	return n > 0, err
}

func prunePreMigrationSnapshots(dir, base string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	prefix := base + ".pre-migrate-"
	names := []string{}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), prefix) && strings.HasSuffix(entry.Name(), ".bak") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for len(names) > keep {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}

// prepareProjectNames renames duplicate project names (ignoring case and
// surrounding whitespace) before migration 012 adds the unique expression
// index. Renaming instead of merging keeps every device and amount attached
// to its original project, so an upgrade never has to guess which duplicate
// was meant. Once renamed, the duplicate is easy to spot and merge by hand.
func prepareProjectNames(database *sql.DB) error {
	var tableCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='projects'`).Scan(&tableCount); err != nil {
		return err
	}
	if tableCount == 0 {
		return nil
	}
	var indexCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_projects_name_nocase'`).Scan(&indexCount); err != nil {
		return err
	}
	if indexCount > 0 {
		return nil
	}
	rows, err := database.Query(`SELECT id,name FROM projects ORDER BY lower(trim(name)),id`)
	if err != nil {
		return err
	}
	type namedID struct {
		id   int64
		name string
	}
	var all []namedID
	for rows.Next() {
		var row namedID
		if err = rows.Scan(&row.id, &row.name); err != nil {
			rows.Close()
			return err
		}
		all = append(all, row)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	used := map[string]bool{}
	for _, row := range all {
		used[strings.ToLower(strings.TrimSpace(row.name))] = true
	}
	seen := map[string]bool{}
	for _, row := range all {
		key := strings.ToLower(strings.TrimSpace(row.name))
		if !seen[key] {
			seen[key] = true
			continue
		}
		base := strings.TrimSpace(row.name)
		candidate := base + " 副本"
		for i := 2; used[strings.ToLower(candidate)]; i++ {
			candidate = fmt.Sprintf("%s 副本 %d", base, i)
		}
		used[strings.ToLower(candidate)] = true
		if _, err = database.Exec(`UPDATE projects SET name=? WHERE id=?`, candidate, row.id); err != nil {
			return err
		}
	}
	return nil
}
