package httpapi

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"maintenance-reminder/internal/auth"
	"maintenance-reminder/internal/systemlog"
)

// A backup is one JSON document that carries the data the program holds, so
// that a copy can be taken before an upgrade and put back after a mistake.
//
// It is not a copy of the SQLite file: the rows are written one by one, which
// lets a file written by an older release be read by a newer one as long as
// the tables it knows about still exist. The trace of the program — the log,
// the sessions and the queue of pushes already sent — is left out, because
// restoring it would send the same reminders a second time.
const (
	backupFormat  = "maintenance-reminder-backup"
	backupVersion = 1
)

// backupTables lists the tables a backup carries, in the order they are
// written and restored. The order follows the foreign keys, so a row is
// always written after the row it points at and can be inserted back one at
// a time with the keys checked.
var backupTables = []string{
	"push_tokens",
	"users",
	"projects",
	"devices",
	"device_maintenance_costs",
	"renewal_followups",
	"strategies",
	"device_strategies",
	"push_templates",
	"settings",
}

// backupLabels names the tables for the person reading the result, so the
// page never shows a table name.
var backupLabels = map[string]string{
	"push_tokens":              "推送令牌",
	"users":                    "账号",
	"projects":                 "项目",
	"devices":                  "设备",
	"device_maintenance_costs": "设备维保金额",
	"renewal_followups":        "续保跟进记录",
	"strategies":               "通知策略",
	"device_strategies":        "设备与策略关联",
	"push_templates":           "推送模板",
	"settings":                 "系统设置",
}

// backupMeta describes the file, so that a restore can tell where it came
// from and refuse a file that is not a backup of this program.
type backupMeta struct {
	Format    string         `json:"format"`
	Version   int            `json:"version"`
	CreatedAt string         `json:"created_at"`
	CreatedBy string         `json:"created_by"`
	Timezone  string         `json:"timezone"`
	Tables    []string       `json:"tables"`
	Counts    map[string]int `json:"counts"`
}

// backupBundle is the document after it has been read.
type backupBundle struct {
	Meta backupMeta
	Data map[string][]map[string]json.RawMessage
}

// backupCounts counts the rows of every table the backup carries.
func (s *Server) backupCounts(ctx context.Context) (map[string]int, error) {
	counts := make(map[string]int, len(backupTables))
	for _, table := range backupTables {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
			return nil, err
		}
		counts[table] = n
	}
	return counts, nil
}

func (s *Server) backupMeta(ctx context.Context, actor string) (backupMeta, error) {
	counts, err := s.backupCounts(ctx)
	if err != nil {
		return backupMeta{}, err
	}
	return backupMeta{
		Format:    backupFormat,
		Version:   backupVersion,
		CreatedAt: time.Now().In(mustLocation(s.timezone())).Format(time.RFC3339),
		CreatedBy: actor,
		Timezone:  s.timezone(),
		Tables:    backupTables,
		Counts:    counts,
	}, nil
}

// writeBackup writes the whole document. The rows are streamed table by
// table, so a large database is never held in memory twice.
func (s *Server) writeBackup(ctx context.Context, w io.Writer, meta backupMeta) error {
	head, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, `{"meta":%s,"data":{`, head); err != nil {
		return err
	}
	digest := sha256.New()
	for i, table := range meta.Tables {
		if i > 0 {
			if _, err = io.WriteString(w, ","); err != nil {
				return err
			}
		}
		if _, err = fmt.Fprintf(w, "%q:[", table); err != nil {
			return err
		}
		_, _ = io.WriteString(digest, "table:"+table+"\n")
		first := true
		err = queryRows(ctx, s.db, `SELECT * FROM `+table, func(row map[string]any) error {
			encoded, e := json.Marshal(row)
			if e != nil {
				return e
			}
			if !first {
				if _, e = io.WriteString(w, ","); e != nil {
					return e
				}
			}
			first = false
			digest.Write(encoded)
			digest.Write([]byte{'\n'})
			_, e = w.Write(encoded)
			return e
		})
		if err != nil {
			return err
		}
		if _, err = io.WriteString(w, "]"); err != nil {
			return err
		}
	}
	checksum := "sha256:" + hex.EncodeToString(digest.Sum(nil))
	_, err = io.WriteString(w, `},"checksum":"`+checksum+`"}`)
	return err
}

// rowQuerier is what both the database and a transaction offer.
type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// queryRows runs a query and hands every row to emit as a map of column name
// to value. The values keep their Go type, so a number stays a number in the
// file instead of becoming a string.
func queryRows(ctx context.Context, q rowQuerier, query string, emit func(map[string]any) error, args ...any) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return err
	}
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err = rows.Scan(pointers...); err != nil {
			return err
		}
		row := make(map[string]any, len(columns))
		for i, name := range columns {
			row[name] = plainValue(values[i])
		}
		if err = emit(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

// plainValue turns a value the driver returned into something that encodes
// to the type it will be read back as.
func plainValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	case int64, float64, bool, string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

// exportBackup downloads the document.
func (s *Server) exportBackup(w http.ResponseWriter, r *http.Request) {
	meta, err := s.backupMeta(r.Context(), currentUser(r).Username)
	if err != nil {
		errorResponse(w, err)
		return
	}
	stamp := time.Now().Format("20060102-150405")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// The plain name is what a browser that ignores filename* saves, the
	// escaped one keeps the Chinese name the page shows.
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="maintenance-backup-%s.json"; filename*=UTF-8''%s`, stamp, url.PathEscape("维保备份-"+stamp+".json")))
	w.Header().Set("Cache-Control", "no-store")
	if err = s.writeBackup(r.Context(), w, meta); err != nil {
		// The status is already sent, so the failure can only be recorded.
		log.Printf("write backup: %v", err)
		return
	}
	s.recordBackupExport(r)
	s.auditMutation(r, systemlog.CategoryData, "backup_exported", "database", 0, backupDetail(meta.Counts))
}

// recordBackupExport remembers when the administrator last downloaded a
// backup, so the dashboard can warn when it is overdue.
func (s *Server) recordBackupExport(r *http.Request) {
	at := time.Now().In(s.businessLocation()).Format(time.RFC3339)
	_, _ = s.db.ExecContext(r.Context(), `INSERT INTO settings(key,value) VALUES('backup.last_export_at',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, at)
}

// importBackup reads a file written by exportBackup and puts it back.
// Read upload limits shared by restore and the pre-restore inspection. A
// backup can be a few tens of megabytes once it carries years of devices.
// restoreConfirmPhrase is the phrase the operator has to type before a
// replace restore clears the current data.
const restoreConfirmPhrase = "清空并恢复"

const (
	maxBackupBytes        = 128 << 20
	maxBackupFormMemory   = 32 << 20
	encryptedBackupMagic  = "MRBAK1\n"
	encryptedBackupHeader = 16 // salt
	encryptedBackupNonce  = 12
)

var (
	errBackupPasswordNeeded = errors.New("加密备份需要输入密码")
	errBackupPasswordWrong  = errors.New("备份密码错误，或备份文件已损坏")
)

// readBackupUpload reads the uploaded file and, when it is an encrypted
// backup, decrypts it with the password supplied in the same multipart form.
// The handler is answered and false is returned on any error.
func (s *Server) readBackupUpload(w http.ResponseWriter, r *http.Request) (plain []byte, encrypted bool, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBackupBytes)
	if err := r.ParseMultipartForm(maxBackupFormMemory); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(w, http.StatusRequestEntityTooLarge, "BACKUP_TOO_LARGE", "备份文件超过 128 MB 限制")
			return nil, false, false
		}
		fail(w, http.StatusBadRequest, "BACKUP_FILE", "请选择有效的备份文件")
		return nil, false, false
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		fail(w, http.StatusBadRequest, "BACKUP_FILE", "请选择备份文件")
		return nil, false, false
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxBackupBytes+1))
	if err != nil {
		fail(w, http.StatusBadRequest, "BACKUP_FILE", "读取备份文件失败")
		return nil, false, false
	}
	if len(raw) > maxBackupBytes {
		fail(w, http.StatusRequestEntityTooLarge, "BACKUP_TOO_LARGE", "备份文件超过 128 MB 限制")
		return nil, false, false
	}
	encrypted = bytes.HasPrefix(raw, []byte(encryptedBackupMagic))
	if !encrypted {
		return raw, false, true
	}
	plain, err = decryptBackup(raw, r.FormValue("password"))
	if err != nil {
		code := "BACKUP_PASSWORD"
		message := errBackupPasswordWrong.Error()
		if errors.Is(err, errBackupPasswordNeeded) {
			message = errBackupPasswordNeeded.Error()
		}
		fail(w, http.StatusBadRequest, code, message)
		return nil, true, false
	}
	return plain, true, true
}

// inspectBackup reads a backup (decrypting it when needed) and reports its
// header, so the page can show what a restore would write before asking the
// person to confirm. It changes nothing.
func (s *Server) inspectBackup(w http.ResponseWriter, r *http.Request) {
	plain, encrypted, okRead := s.readBackupUpload(w, r)
	if !okRead {
		return
	}
	bundle, err := parseBackup(bytes.NewReader(plain))
	if err != nil {
		fail(w, http.StatusBadRequest, "BACKUP_INVALID", err.Error())
		return
	}
	s.auditMutation(r, systemlog.CategoryData, "backup_inspected", "database", 0, fmt.Sprintf("备份时间=%s 加密=%t", bundle.Meta.CreatedAt, encrypted))
	ok(w, map[string]any{"source": bundle.Meta, "encrypted": encrypted})
}

// exportEncryptedBackup writes the same document as exportBackup, encrypted
// with a password. The whole plaintext is built in memory first because the
// checksum has to be known before it can be authenticated; normal backups of
// a single-site installation are small enough for that and the upload limit
// caps an imported file at 128 MB.
func (s *Server) exportEncryptedBackup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if decode(r, &req) != nil {
		fail(w, http.StatusBadRequest, "BAD_REQUEST", "请求格式错误")
		return
	}
	if len(strings.TrimSpace(req.Password)) < 8 {
		fail(w, http.StatusBadRequest, "VALIDATION", "加密密码至少需要 8 位")
		return
	}
	meta, err := s.backupMeta(r.Context(), currentUser(r).Username)
	if err != nil {
		errorResponse(w, err)
		return
	}
	var plain bytes.Buffer
	if err = s.writeBackup(r.Context(), &plain, meta); err != nil {
		errorResponse(w, err)
		return
	}
	sealed, err := encryptBackup(plain.Bytes(), req.Password)
	if err != nil {
		errorResponse(w, err)
		return
	}
	stamp := time.Now().Format("20060102-150405")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="maintenance-backup-%s.mrbak"; filename*=UTF-8''%s`, stamp, url.PathEscape("维保加密备份-"+stamp+".mrbak")))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Backup-Encrypted", "1")
	if _, err = w.Write(sealed); err != nil {
		log.Printf("write encrypted backup: %v", err)
		return
	}
	s.recordBackupExport(r)
	s.auditMutation(r, systemlog.CategoryData, "backup_exported_encrypted", "database", 0, backupDetail(meta.Counts))
}

// encryptBackup uses Argon2id to derive a 256-bit key and AES-GCM to seal
// the plaintext. The magic bytes are authenticated as additional data, so
// a truncated or modified header is rejected before decryption.
func encryptBackup(plain []byte, password string) ([]byte, error) {
	salt := make([]byte, encryptedBackupHeader)
	if _, err := cryptorand.Read(salt); err != nil {
		return nil, err
	}
	nonce := make([]byte, encryptedBackupNonce)
	if _, err := cryptorand.Read(nonce); err != nil {
		return nil, err
	}
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(encryptedBackupMagic)+encryptedBackupHeader+encryptedBackupNonce+len(plain)+gcm.Overhead())
	out = append(out, encryptedBackupMagic...)
	out = append(out, salt...)
	out = append(out, nonce...)
	out = gcm.Seal(out, nonce, plain, []byte(encryptedBackupMagic))
	return out, nil
}

func decryptBackup(raw []byte, password string) ([]byte, error) {
	if !bytes.HasPrefix(raw, []byte(encryptedBackupMagic)) {
		return raw, nil
	}
	if password == "" {
		return nil, errBackupPasswordNeeded
	}
	head := len(encryptedBackupMagic) + encryptedBackupHeader + encryptedBackupNonce
	if len(raw) < head+16 {
		return nil, errBackupPasswordWrong
	}
	salt := raw[len(encryptedBackupMagic) : len(encryptedBackupMagic)+encryptedBackupHeader]
	nonce := raw[len(encryptedBackupMagic)+encryptedBackupHeader : head]
	sealed := raw[head:]
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errBackupPasswordWrong
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errBackupPasswordWrong
	}
	plain, err := gcm.Open(nil, nonce, sealed, []byte(encryptedBackupMagic))
	if err != nil {
		return nil, errBackupPasswordWrong
	}
	return plain, nil
}

// importBackup reads a file written by exportBackup (or its encrypted form)
// and puts it back.
func (s *Server) importBackup(w http.ResponseWriter, r *http.Request) {
	plain, encrypted, okRead := s.readBackupUpload(w, r)
	if !okRead {
		return
	}
	// "replace" puts the file back as it was, "merge" only adds what is
	// missing. Replacing is what a restore means, so it is the default.
	mode := strings.TrimSpace(r.FormValue("mode"))
	if mode != "merge" {
		mode = "replace"
	}
	// Replacing the data wipes what is there now. It cannot happen on a
	// stray click: the caller must repeat the exact phrase shown in the
	// confirmation dialog. Merge is additive and does not need it.
	if mode == "replace" && strings.TrimSpace(r.FormValue("confirm")) != restoreConfirmPhrase {
		fail(w, http.StatusBadRequest, "BACKUP_CONFIRM", "覆盖恢复需要输入确认词“"+restoreConfirmPhrase+"”")
		return
	}
	bundle, err := parseBackup(bytes.NewReader(plain))
	if err != nil {
		fail(w, http.StatusBadRequest, "BACKUP_INVALID", err.Error())
		return
	}

	// A restore that replaces the data keeps a copy of what is there now, so
	// that a file picked by mistake can be undone.
	safety := ""
	if mode == "replace" {
		if name, e := s.writeSafetyBackup(r.Context(), currentUser(r).Username); e != nil {
			log.Printf("write safety backup: %v", e)
		} else {
			safety = name
		}
	}

	restored, err := s.restoreBackup(r, bundle, mode)
	if err != nil {
		log.Printf("restore backup: %v", err)
		fail(w, http.StatusBadRequest, "BACKUP_RESTORE", "恢复失败，现有数据没有改变："+firstLine(err.Error()))
		return
	}
	encryptedNote := ""
	if encrypted {
		encryptedNote = " 加密=是"
	}
	s.auditMutation(r, systemlog.CategoryData, "backup_restored", "database", 0, fmt.Sprintf("方式=%s 备份时间=%s%s 恢复=%s", mode, bundle.Meta.CreatedAt, encryptedNote, backupDetail(restored)))
	ok(w, map[string]any{
		"mode":          mode,
		"restored":      restored,
		"labels":        backupLabels,
		"safety_backup": safety,
		"source":        bundle.Meta,
	})
}

// parseBackup reads the document and checks that it is a backup of this
// program before anything is changed.
func parseBackup(r io.Reader) (*backupBundle, error) {
	var raw struct {
		Meta     backupMeta                              `json:"meta"`
		Data     map[string][]map[string]json.RawMessage `json:"data"`
		Checksum string                                  `json:"checksum"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, errors.New("备份文件不是有效的 JSON，可能没有下载完整")
	}
	if raw.Meta.Format != backupFormat {
		return nil, errors.New("这不是本系统的备份文件")
	}
	if raw.Meta.Version <= 0 || raw.Meta.Version > backupVersion {
		return nil, fmt.Errorf("备份文件版本 %d 不受支持，请先升级程序", raw.Meta.Version)
	}
	if len(raw.Data) == 0 {
		return nil, errors.New("备份文件里没有数据")
	}
	if raw.Checksum != "" {
		tables := raw.Meta.Tables
		if len(tables) == 0 {
			tables = backupTables
		}
		expected, err := backupChecksum(tables, raw.Data)
		if err != nil {
			return nil, errors.New("备份文件校验失败：内容无法读取")
		}
		if !strings.EqualFold(strings.TrimSpace(raw.Checksum), expected) {
			return nil, errors.New("备份文件校验失败：内容可能已损坏或被修改，请重新下载备份")
		}
	}
	return &backupBundle{Meta: raw.Meta, Data: raw.Data}, nil
}

// backupChecksum hashes the rows in table order with the same canonical row
// encoding the writer emits. Older files have no checksum; their checksum
// field is empty and they remain restorable.
func backupChecksum(tables []string, data map[string][]map[string]json.RawMessage) (string, error) {
	digest := sha256.New()
	for _, table := range tables {
		_, _ = io.WriteString(digest, "table:"+table+"\n")
		for _, row := range data[table] {
			encoded, err := json.Marshal(row)
			if err != nil {
				return "", err
			}
			digest.Write(encoded)
			digest.Write([]byte{'\n'})
		}
	}
	return "sha256:" + hex.EncodeToString(digest.Sum(nil)), nil
}

// tableShape is the ordered column list of a table.
type tableShape struct {
	names []string
	set   map[string]bool
}

func shapeOf(ctx context.Context, tx *sql.Tx, table string) (tableShape, error) {
	shape := tableShape{set: map[string]bool{}}
	err := queryRows(ctx, tx, `PRAGMA table_info(`+table+`)`, func(row map[string]any) error {
		if name, ok := row["name"].(string); ok {
			shape.names = append(shape.names, name)
			shape.set[name] = true
		}
		return nil
	})
	return shape, err
}

// restoreBackup writes the rows back in one transaction, so that a file that
// turns out to be wrong leaves the database as it was.
func (s *Server) restoreBackup(r *http.Request, bundle *backupBundle, mode string) (map[string]int, error) {
	ctx := r.Context()
	user := currentUser(r)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// The account that runs the restore and its session are read first: the
	// rows of the users table are about to be replaced, and locking the
	// administrator out of the program would leave no way back in.
	account, err := readRow(ctx, tx, `SELECT * FROM users WHERE id=?`, user.ID)
	if err != nil {
		return nil, err
	}
	session, err := readRow(ctx, tx, `SELECT * FROM sessions WHERE token_hash=?`, sessionHash(r))
	if err != nil {
		return nil, err
	}

	if mode == "replace" {
		for i := len(backupTables) - 1; i >= 0; i-- {
			if _, err = tx.ExecContext(ctx, `DELETE FROM `+backupTables[i]); err != nil {
				return nil, err
			}
		}
	}

	restored := make(map[string]int, len(backupTables))
	for _, table := range backupTables {
		shape, err := shapeOf(ctx, tx, table)
		if err != nil {
			return nil, err
		}
		written := 0
		for _, row := range bundle.Data[table] {
			values := make(map[string]any, len(row))
			for name, value := range row {
				if shape.set[name] {
					values[name] = decodeCell(value)
				}
			}
			n, err := insertRow(ctx, tx, table, shape, values, mode == "merge")
			if err != nil {
				return nil, fmt.Errorf("%s：%w", table, err)
			}
			written += n
		}
		restored[table] = written
	}

	if err = keepCurrentAccount(ctx, tx, account, session); err != nil {
		return nil, err
	}
	return restored, tx.Commit()
}

// keepCurrentAccount makes sure the person who ran the restore can still
// sign in afterwards. The account they are using is kept exactly as it is
// now, so a backup taken with another password can never lock them out, and
// their session survives the replacement of the users table.
func keepCurrentAccount(ctx context.Context, tx *sql.Tx, account map[string]any, session map[string]any) error {
	username, _ := account["username"].(string)
	if username == "" {
		return nil
	}
	shape, err := shapeOf(ctx, tx, "users")
	if err != nil {
		return err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE username=?`, username).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		values := make(map[string]any, len(account))
		for name, value := range account {
			if name != "id" {
				values[name] = value
			}
		}
		if _, err = insertRow(ctx, tx, "users", shape, values, false); err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE username=?`, username).Scan(&id); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if _, err = tx.ExecContext(ctx, `UPDATE users SET password_hash=?,role=?,active=?,must_change_password=?,pushplus_token=?,push_token_id=? WHERE id=?`,
			account["password_hash"], account["role"], account["active"], account["must_change_password"],
			account["pushplus_token"], account["push_token_id"], id); err != nil {
			return err
		}
	}
	if session == nil || id == 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO sessions(token_hash,user_id,csrf_token,expires_at) VALUES(?,?,?,?)`,
		session["token_hash"], id, session["csrf_token"], session["expires_at"])
	return err
}

func sessionHash(r *http.Request) string {
	c, err := r.Cookie("maintenance_session")
	if err != nil {
		return ""
	}
	return auth.TokenHash(c.Value)
}

// readRow returns one row as a map, or nil when there is none.
func readRow(ctx context.Context, tx *sql.Tx, query string, args ...any) (map[string]any, error) {
	var row map[string]any
	err := queryRows(ctx, tx, query, func(x map[string]any) error {
		row = x
		return nil
	}, args...)
	return row, err
}

// insertRow writes one row and returns how many rows it wrote: a merge keeps
// the row that is already there, so the count can be zero.
func insertRow(ctx context.Context, tx *sql.Tx, table string, shape tableShape, values map[string]any, keepExisting bool) (int, error) {
	names := make([]string, 0, len(values))
	args := make([]any, 0, len(values))
	marks := make([]string, 0, len(values))
	for _, name := range shape.names {
		value, ok := values[name]
		if !ok {
			continue
		}
		names = append(names, name)
		args = append(args, value)
		marks = append(marks, "?")
	}
	if len(names) == 0 {
		return 0, nil
	}
	verb := "INSERT"
	if keepExisting {
		verb = "INSERT OR IGNORE"
	}
	statement := fmt.Sprintf(`%s INTO %s(%s) VALUES(%s)`, verb, table, strings.Join(names, ","), strings.Join(marks, ","))
	res, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// decodeCell turns the value read from the file back into the type the
// column holds.
func decodeCell(raw json.RawMessage) any {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return nil
	}
	if text[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		return text
	}
	switch text {
	case "true":
		return int64(1)
	case "false":
		return int64(0)
	}
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(text, 64); err == nil {
		return f
	}
	return text
}

// The copy taken before a restore lives beside the database, so that it can
// be downloaded from the settings page and put back.
var safetyNamePattern = regexp.MustCompile(`^pre-restore-\d{8}-\d{6}(?:-[0-9a-f]{8})?\.json$`)

func (s *Server) backupDir() string {
	if strings.TrimSpace(s.dbPath) == "" {
		return filepath.Join(os.TempDir(), "maintenance-reminder-backups")
	}
	return filepath.Join(filepath.Dir(s.dbPath), "backups")
}

func (s *Server) writeSafetyBackup(ctx context.Context, actor string) (string, error) {
	meta, err := s.backupMeta(ctx, actor)
	if err != nil {
		return "", err
	}
	dir := s.backupDir()
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	stamp := "pre-restore-" + time.Now().Format("20060102-150405")
	var file *os.File
	var name string
	for attempt := 0; ; attempt++ {
		name = stamp + ".json"
		if attempt > 0 {
			suffix := make([]byte, 4)
			if _, err = cryptorand.Read(suffix); err != nil {
				return "", err
			}
			name = stamp + "-" + hex.EncodeToString(suffix) + ".json"
		}
		// O_EXCL guarantees a second restore in the same second can never
		// overwrite the first copy, which may be the only way back.
		file, err = os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			break
		}
		if !os.IsExist(err) || attempt > 32 {
			return "", err
		}
	}
	writeErr := s.writeBackup(ctx, file, meta)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(filepath.Join(dir, name))
		return "", writeErr
	}
	pruneSafetyBackups(dir, 10)
	return name, nil
}

// listSafetyBackups describes the pre-restore copies from newest to oldest.
// It is shared by the backup panel and the operator status endpoint.
func (s *Server) listSafetyBackups() ([]map[string]any, error) {
	dir := s.backupDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []map[string]any{}, nil
		}
		return nil, err
	}
	out := []map[string]any{}
	for _, entry := range entries {
		if entry.IsDir() || !safetyNamePattern.MatchString(entry.Name()) {
			continue
		}
		info, e := entry.Info()
		if e != nil {
			continue
		}
		out = append(out, map[string]any{
			"name":       entry.Name(),
			"size":       info.Size(),
			"created_at": info.ModTime().Format("2006-01-02 15:04:05"),
			"age_hours":  time.Since(info.ModTime()).Hours(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) > out[j]["name"].(string) })
	return out, nil
}

// pruneSafetyBackups keeps the newest few copies so that the folder does not
// grow without a limit.
func pruneSafetyBackups(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && safetyNamePattern.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for len(names) > keep {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}

// backupInfo tells the page what a backup would carry right now, so that the
// counts can be shown before the file is downloaded.
func (s *Server) backupInfo(w http.ResponseWriter, r *http.Request) {
	counts, err := s.backupCounts(r.Context())
	if err != nil {
		errorResponse(w, err)
		return
	}
	items := make([]map[string]any, 0, len(backupTables))
	for _, table := range backupTables {
		items = append(items, map[string]any{"table": table, "label": backupLabels[table], "count": counts[table]})
	}
	safety, err := s.listSafetyBackups()
	if err != nil {
		errorResponse(w, err)
		return
	}
	backupState := s.latestBackupInfo(r.Context())
	ok(w, map[string]any{
		"counts": items, "safety": safety, "format": backupFormat, "version": backupVersion,
		"encrypted_supported": true,
		"latest":              backupState,
		"restore_confirm":     restoreConfirmPhrase,
		"key_separation": map[string]any{
			"required": true,
			"title":    "主密钥必须和数据库分开备份",
			"message":  "推送令牌使用主密钥加密（maintenance.key 文件，或环境变量 MAINTENANCE_SECRET_KEY）。备份文件里没有这把密钥，请把主密钥文件单独保存在安全的地方；如果丢失主密钥，所有已保存的推送令牌都需要重新录入。",
		},
	})
}

func (s *Server) downloadSafetyBackup(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !safetyNamePattern.MatchString(name) {
		fail(w, http.StatusBadRequest, "BACKUP_NAME", "备份文件名无效")
		return
	}
	path := filepath.Join(s.backupDir(), name)
	if _, err := os.Stat(path); err != nil {
		fail(w, http.StatusNotFound, "BACKUP_MISSING", "备份文件不存在")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename="+name)
	w.Header().Set("Cache-Control", "no-store")
	s.auditMutation(r, systemlog.CategoryData, "backup_safety_downloaded", "database", 0, "副本="+name)
	http.ServeFile(w, r, path)
}

// backupDetail writes the counts of a backup as one line for the log.
func backupDetail(counts map[string]int) string {
	parts := make([]string, 0, len(counts))
	for _, table := range backupTables {
		if n, ok := counts[table]; ok {
			parts = append(parts, fmt.Sprintf("%s=%d", table, n))
		}
	}
	return strings.Join(parts, " ")
}

// firstLine keeps an error message to one line, so that it reads well in the
// notice the page shows.
func firstLine(message string) string {
	if i := strings.IndexByte(message, '\n'); i >= 0 {
		return message[:i]
	}
	return message
}
