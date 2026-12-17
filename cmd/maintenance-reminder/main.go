package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"maintenance-reminder/internal/auth"
	"maintenance-reminder/internal/config"
	"maintenance-reminder/internal/db"
	"maintenance-reminder/internal/httpapi"
	"maintenance-reminder/internal/instance"
	"maintenance-reminder/internal/push"
	"maintenance-reminder/internal/scheduler"
	"maintenance-reminder/internal/secrets"
	"maintenance-reminder/internal/systemlog"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	configPath := flag.String("config", "config.yaml", "path to YAML configuration")
	showVersion := flag.Bool("version", false, "print version and exit")
	checkConfig := flag.Bool("check-config", false, "validate configuration and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("maintenance-reminder", version)
		return
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))
	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if *checkConfig {
		if err := checkConfigFiles(cfg); err != nil {
			log.Fatalf("config check failed: %v", err)
		}
		fmt.Printf("配置检查通过：监听=%s 数据库=%s 时区=%s 安全Cookie=%t TLS=%t 保留天数=%d 补发窗口=%s\n",
			cfg.HTTP.Listen, cfg.Database, cfg.Timezone, cfg.HTTP.SecureCookie,
			strings.TrimSpace(cfg.HTTP.TLSCert) != "", cfg.RetentionDays, time.Duration(cfg.ReminderCatchUpWindow))
		return
	}
	lock, err := instance.Acquire(cfg.Database + ".lock")
	if err != nil {
		log.Fatalf("acquire instance lock: %v", err)
	}
	defer lock.Close()
	database, err := db.Open(cfg.Database)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	if err := configureSecrets(cfg, *configPath, database); err != nil {
		database.Close()
		log.Fatalf("configure credentials: %v", err)
	}
	var count int
	if err = database.QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin' AND active=1`).Scan(&count); err != nil {
		database.Close()
		log.Fatalf("check administrator: %v", err)
	}
	if cfg.HTTP.Listen == "" || count == 0 {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			database.Close()
			log.Fatalf("首次运行需要交互式终端，请在服务器控制台运行程序完成端口和管理员初始化")
		}
		listener, setupErr := firstRun(*configPath, &cfg, database, fdLineReader{file: os.Stdin}, os.Stdin, os.Stdout, count == 0)
		if setupErr != nil {
			database.Close()
			log.Fatalf("首次初始化失败：%v", setupErr)
		}
		serve(cfg, database, listener)
		return
	}
	listener, err := net.Listen("tcp4", cfg.HTTP.Listen)
	if err != nil {
		database.Close()
		log.Fatalf("bind %s: %v (port may already be in use)", cfg.HTTP.Listen, err)
	}
	serve(cfg, database, listener)
}

func firstRun(configPath string, cfg *config.Config, database *sql.DB, reader lineReader, in *os.File, out *os.File, createAccount bool) (net.Listener, error) {
	var credentials func() (string, string, error)
	if createAccount {
		credentials = func() (string, string, error) {
			return promptCredentials(reader, in, out)
		}
	}
	return firstRunWith(configPath, cfg, database, reader, out, credentials)
}

// promptCredentials asks for the administrator username and a confirmed hidden
// password on the terminal.
func promptCredentials(reader lineReader, in *os.File, out *os.File) (string, string, error) {
	fmt.Fprintf(out, "管理员用户名（回车使用 admin）：")
	username, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, os.ErrClosed) {
		return "", "", err
	}
	username = strings.TrimSpace(username)
	if username == "" {
		username = "admin"
	}
	if err = validateUsername(username); err != nil {
		return "", "", err
	}
	password, err := promptPassword(in, out)
	if err != nil {
		return "", "", err
	}
	return username, password, nil
}

// firstRunWith performs the interactive setup using an injected credential
// provider so the flow can be tested without a terminal. A nil provider skips
// account creation.
func firstRunWith(configPath string, cfg *config.Config, database *sql.DB, reader lineReader, out io.Writer, credentials func() (string, string, error)) (net.Listener, error) {
	var listener net.Listener
	var err error
	if cfg.HTTP.Listen == "" {
		listener, err = chooseListener(reader, out)
	} else {
		listener, err = net.Listen("tcp4", cfg.HTTP.Listen)
	}
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = listener.Close()
		}
	}()
	if credentials != nil {
		username, password, credErr := credentials()
		if credErr != nil {
			return nil, credErr
		}
		if err = validateUsername(username); err != nil {
			return nil, err
		}
		if err = createAdmin(database, username, password); err != nil {
			return nil, err
		}
	} else if err = verifyAdmin(database); err != nil {
		return nil, err
	}
	cfg.HTTP.Listen = listener.Addr().String()
	if err = config.Save(configPath, *cfg); err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "初始化完成，监听 %s。可使用服务器 IP 或域名访问；请配置云防火墙/安全组。\n", cfg.HTTP.Listen)
	keep = true
	return listener, nil
}

// configureSecrets loads (or creates) the master key and encrypts tokens
// written by older releases. Losing this key makes stored tokens unreadable,
// so it must live outside the database and backups, with mode 0600.
func configureSecrets(cfg config.Config, configPath string, database *sql.DB) error {
	keyFile := strings.TrimSpace(cfg.SecretKeyFile)
	if keyFile == "" {
		keyFile = filepath.Join(filepath.Dir(configPath), "maintenance.key")
	}
	key, err := secrets.LoadKey(keyFile, os.Getenv("MAINTENANCE_SECRET_KEY"))
	if err != nil {
		return err
	}
	if err := secrets.Configure(key); err != nil {
		return err
	}
	return push.EncryptLegacyTokens(database)
}

func checkConfigFiles(cfg config.Config) error {
	for label, path := range map[string]string{"http.tls_cert": cfg.HTTP.TLSCert, "http.tls_key": cfg.HTTP.TLSKey} {
		if strings.TrimSpace(path) == "" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		if info.IsDir() {
			return fmt.Errorf("%s 指向的是目录：%s", label, path)
		}
	}
	return nil
}

func serve(cfg config.Config, database *sql.DB, listener net.Listener) {
	defer database.Close()
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	jobs := &scheduler.Scheduler{DB: database, Config: cfg, Push: push.NewClient(), Log: &systemlog.Logger{DB: database}}
	jobsDone := make(chan struct{})
	go func() {
		defer close(jobsDone)
		jobs.Run(ctx)
	}()
	server := &http.Server{
		Handler:           httpapi.New(database, cfg.Database, cfg).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       3 * time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	useTLS := strings.TrimSpace(cfg.HTTP.TLSCert) != "" && strings.TrimSpace(cfg.HTTP.TLSKey) != ""
	scheme := "http"
	if useTLS {
		scheme = "https"
	} else if host, _, err := net.SplitHostPort(cfg.HTTP.Listen); err == nil && host != "" && host != "127.0.0.1" && host != "localhost" && host != "::1" {
		log.Printf("warning: listening on %s without TLS; put a reverse proxy in front or configure http.tls_cert/http.tls_key and secure_cookie", cfg.HTTP.Listen)
	}
	if !cfg.HTTP.SecureCookie && useTLS {
		log.Printf("warning: TLS is enabled but http.secure_cookie is false; set it to true so the session cookie is only sent over HTTPS")
	}
	log.Printf("maintenance reminder listening on %s://%s", scheme, listener.Addr())
	var serveErr error
	if useTLS {
		serveErr = server.ServeTLS(listener, cfg.HTTP.TLSCert, cfg.HTTP.TLSKey)
	} else {
		serveErr = server.Serve(listener)
	}
	stop()
	select {
	case <-jobsDone:
	case <-time.After(5 * time.Second):
		log.Printf("warning: scheduler did not stop within 5s")
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		log.Fatal(serveErr)
	}
}

func validateUsername(username string) error {
	if len(username) > 64 || strings.ContainsAny(username, " \t\r\n") {
		return fmt.Errorf("用户名不能包含空白且不能超过 64 个字符")
	}
	return nil
}

func createAdmin(database interface {
	Exec(string, ...any) (sql.Result, error)
}, username, password string) error {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	_, err = database.Exec(`INSERT INTO users(username,password_hash,role,must_change_password) VALUES(?,?,'admin',1)`, username, hash)
	return err
}

func verifyAdmin(database interface{ QueryRow(string, ...any) *sql.Row }) error {
	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin' AND active=1`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("数据库中没有启用的管理员账号；请确认数据库文件或重新完成初始化")
	}
	return nil
}
