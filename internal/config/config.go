package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the fully resolved runtime configuration: YAML file values with
// secrets and overrides applied from the environment.
//
// Secrets (bot token, DB/Redis passwords) belong in .env, never in the YAML
// file, which is version controlled.
type Config struct {
	HTTPPort int `yaml:"httpPort"`
	// HTTPHost restricts the listen interface. Set to 127.0.0.1 when a reverse
	// proxy fronts the console so the port isn't exposed on public interfaces.
	// Empty means listen on all interfaces.
	HTTPHost string       `yaml:"httpHost"`
	MySQL    MySQLConfig  `yaml:"mysql"`
	Redis    RedisConfig  `yaml:"redis"`
	Telegram Telegram     `yaml:"telegram"`
	Admin    Admin        `yaml:"admin"`
	Web      Web          `yaml:"web"`
	Notify   NotifyConfig `yaml:"notify"`
	Log      LogConfig    `yaml:"log"`

	// Env is the active environment name (from APP_ENV), e.g. "local".
	Env string `yaml:"-"`
}

type MySQLConfig struct {
	Host          string `yaml:"host"`
	Port          int    `yaml:"port"`
	User          string `yaml:"user"`
	Password      string `yaml:"password"` // 建议留空，用 .env 的 MYSQL_PASSWORD
	DBName        string `yaml:"dbName"`
	RetentionDays int    `yaml:"retentionDays"`
}

type RedisConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Password string `yaml:"password"` // 建议留空，用 .env 的 REDIS_PASSWORD
	DB       int    `yaml:"db"`
}

type Telegram struct {
	// BotToken 必须来自 .env 的 TELEGRAM_BOT_TOKEN，不要写进 YAML。
	BotToken string `yaml:"-"`
	// Enabled 控制是否启动 Telegram 长轮询。缺省为 true；本地只测网站时
	// 可设 TELEGRAM_ENABLED=false，避免与线上同一个 bot token 抢占更新。
	Enabled *bool `yaml:"enabled"`
}

// IsEnabled defaults to true when the field is absent from config.
func (t Telegram) IsEnabled() bool { return t.Enabled == nil || *t.Enabled }

type LogConfig struct {
	// Dir 日志目录。相对路径按配置目录（-dir 参数）解析，而非进程工作目录。
	// 留空则只输出到 stderr（由 journald 收集）
	Dir string `yaml:"dir"`
	// Level: debug / info / warn / error
	Level string `yaml:"level"`
	// Console 同时输出到 stderr，systemd 环境下建议保持 true
	Console bool `yaml:"console"`
	// MaxSizeMB 单个日志文件上限（MB），超过则切分，默认 10
	MaxSizeMB int `yaml:"maxSizeMB"`
	// MaxFiles 最多保留的历史文件数，0 表示不清理
	MaxFiles int `yaml:"maxFiles"`
	// JSON 输出机器可读格式，便于日志采集
	JSON bool `yaml:"json"`
}

type Admin struct {
	// TelegramIDs are the platform administrators' Telegram user ids.
	TelegramIDs []int64 `yaml:"telegramIds"`
	// BaseURL is the public HTTPS origin of the admin console; the Telegram
	// Login Widget callback is derived from it.
	BaseURL string `yaml:"baseUrl"`
	// BotUsername renders the Login Widget when Telegram is unreachable at
	// startup. Normally resolved from the API, so this is only a fallback.
	BotUsername string `yaml:"botUsername"`
	// UploadDir stores leader uploads (Gcash QR codes). Relative paths resolve
	// against the config directory, same as Log.Dir.
	UploadDir string `yaml:"uploadDir"`
	// BasePath mounts the console under a URL prefix, e.g. "/admin".
	// Empty means the console is served from the root.
	//
	// Use an unguessable value to keep the console out of scanners' reach.
	// This is obscurity, not access control: Telegram login still gates every
	// page, so a leaked path alone grants nothing.
	BasePath string `yaml:"basePath"`
}

// Web configures the standalone ordering website (see
// doc/web-platform-design.md). Omitted Enabled means enabled.
type Web struct {
	Enabled         *bool `yaml:"enabled"`
	SessionTTLHours int   `yaml:"sessionTTLHours"`
}

// IsEnabled defaults to true when the field is absent from config.
func (w Web) IsEnabled() bool { return w.Enabled == nil || *w.Enabled }

// WebCanServe reports whether the website can take the root path: it needs the
// admin console out of the way under its own prefix. When the console sits at
// root, the website is skipped (the caller logs a warning).
func (c *Config) WebCanServe() bool {
	return c.Web.IsEnabled() && strings.TrimSpace(c.Admin.BasePath) != ""
}

// NotifyConfig tunes the durable notification outbox dispatcher.
type NotifyConfig struct {
	IntervalSeconds int `yaml:"intervalSeconds"`
	MaxAgeHours     int `yaml:"maxAgeHours"`
}

func (n NotifyConfig) Interval() time.Duration {
	if n.IntervalSeconds <= 0 {
		return 10 * time.Second
	}
	return time.Duration(n.IntervalSeconds) * time.Second
}

func (n NotifyConfig) MaxAge() time.Duration {
	if n.MaxAgeHours <= 0 {
		return 168 * time.Hour
	}
	return time.Duration(n.MaxAgeHours) * time.Hour
}

// Load resolves configuration in this order (later wins):
//
//  1. conf/dishbot.<APP_ENV>.yml
//  2. environment variables (including those loaded from .env)
//
// dir is the directory holding .env and conf/; pass "" for the working directory.
func Load(dir string) (*Config, error) {
	if dir == "" {
		dir = "."
	}
	if err := LoadDotEnv(filepath.Join(dir, ".env")); err != nil {
		return nil, fmt.Errorf("读取 .env 失败: %w", err)
	}

	env := os.Getenv("APP_ENV")
	if env == "" {
		env = "local"
	}

	path, err := findConfigFile(dir, env)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}

	cfg := &Config{Env: env}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
	}

	cfg.applyEnvOverrides()
	cfg.applyDefaults()
	cfg.resolvePaths(dir)

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// resolvePaths anchors relative paths to the config directory rather than the
// process working directory, so the service behaves the same however it's
// launched (systemd, shell, or a different cwd).
func (c *Config) resolvePaths(dir string) {
	if c.Log.Dir != "" && !filepath.IsAbs(c.Log.Dir) {
		c.Log.Dir = filepath.Join(dir, c.Log.Dir)
	}
	if c.Admin.UploadDir == "" {
		c.Admin.UploadDir = "uploads"
	}
	if !filepath.IsAbs(c.Admin.UploadDir) {
		c.Admin.UploadDir = filepath.Join(dir, c.Admin.UploadDir)
	}
}

// applyEnvOverrides lets environment variables override file values. Secrets
// (bot token, DB password) are normally supplied this way so they stay out of
// version-controlled JSON.
func (c *Config) applyEnvOverrides() {
	if v := os.Getenv("TELEGRAM_BOT_TOKEN"); v != "" {
		c.Telegram.BotToken = v
	}
	if v := os.Getenv("MYSQL_HOST"); v != "" {
		c.MySQL.Host = v
	}
	if v := os.Getenv("MYSQL_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.MySQL.Port = n
		}
	}
	if v := os.Getenv("MYSQL_USER"); v != "" {
		c.MySQL.User = v
	}
	if v, ok := os.LookupEnv("MYSQL_PASSWORD"); ok {
		c.MySQL.Password = v
	}
	if v := os.Getenv("MYSQL_DBNAME"); v != "" {
		c.MySQL.DBName = v
	}
	if v := os.Getenv("HTTP_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.HTTPPort = n
		}
	}
	if v := os.Getenv("HTTP_HOST"); v != "" {
		c.HTTPHost = v
	}
	if v := os.Getenv("LOG_DIR"); v != "" {
		c.Log.Dir = v
	}
	if v := os.Getenv("LOG_LEVEL"); v != "" {
		c.Log.Level = v
	}
	if v := os.Getenv("ADMIN_BASE_URL"); v != "" {
		c.Admin.BaseURL = v
	}
	if v := os.Getenv("ADMIN_BASE_PATH"); v != "" {
		c.Admin.BasePath = v
	}
	if v := os.Getenv("ADMIN_BOT_USERNAME"); v != "" {
		c.Admin.BotUsername = v
	}
	if v := os.Getenv("ADMIN_TELEGRAM_IDS"); v != "" {
		c.Admin.TelegramIDs = parseIDList(v)
	}
	if v, ok := os.LookupEnv("REDIS_PASSWORD"); ok {
		c.Redis.Password = v
	}
	if v := os.Getenv("TELEGRAM_ENABLED"); v != "" {
		enabled := v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
		c.Telegram.Enabled = &enabled
	}
	if v := os.Getenv("WEB_ENABLED"); v != "" {
		enabled := v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
		c.Web.Enabled = &enabled
	}
	if v := os.Getenv("WEB_SESSION_TTL_HOURS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Web.SessionTTLHours = n
		}
	}
	if v := os.Getenv("NOTIFY_INTERVAL_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Notify.IntervalSeconds = n
		}
	}
	if v := os.Getenv("NOTIFY_MAX_AGE_HOURS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Notify.MaxAgeHours = n
		}
	}
}

// findConfigFile accepts either .yml or .yaml for the active environment.
func findConfigFile(dir, env string) (string, error) {
	candidates := []string{
		filepath.Join(dir, "conf", fmt.Sprintf("dishbot.%s.yml", env)),
		filepath.Join(dir, "conf", fmt.Sprintf("dishbot.%s.yaml", env)),
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("找不到配置文件：%s（APP_ENV=%s）", strings.Join(candidates, " 或 "), env)
}

func parseIDList(s string) []int64 {
	var out []int64
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if id, err := strconv.ParseInt(part, 10, 64); err == nil {
			out = append(out, id)
		}
	}
	return out
}

func (c *Config) applyDefaults() {
	if c.HTTPPort == 0 {
		c.HTTPPort = 8090
	}
	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	if c.Log.MaxSizeMB == 0 {
		c.Log.MaxSizeMB = 10
	}
	if c.Log.MaxFiles == 0 {
		c.Log.MaxFiles = 30
	}
	if c.MySQL.Port == 0 {
		c.MySQL.Port = 3306
	}
	if c.MySQL.Host == "" {
		c.MySQL.Host = "127.0.0.1"
	}
	if c.Web.SessionTTLHours == 0 {
		c.Web.SessionTTLHours = 168
	}
	if c.Notify.IntervalSeconds == 0 {
		c.Notify.IntervalSeconds = 10
	}
	if c.Notify.MaxAgeHours == 0 {
		c.Notify.MaxAgeHours = 168
	}
}

// WebSessionTTL is the lifetime of a website login session.
func (c *Config) WebSessionTTL() time.Duration {
	if c.Web.SessionTTLHours <= 0 {
		return 168 * time.Hour
	}
	return time.Duration(c.Web.SessionTTLHours) * time.Hour
}

func (c *Config) Validate() error {
	if c.Telegram.BotToken == "" {
		return fmt.Errorf("缺少 Telegram bot token：请在 .env 中设置 TELEGRAM_BOT_TOKEN，或在配置文件中填写 telegram.botToken")
	}
	if c.MySQL.User == "" || c.MySQL.DBName == "" {
		return fmt.Errorf("MySQL 配置不完整：需要 user 和 dbName")
	}
	if len(c.Admin.TelegramIDs) == 0 {
		return fmt.Errorf("未配置平台管理员：请设置 admin.telegramIds 或环境变量 ADMIN_TELEGRAM_IDS")
	}
	return nil
}

// DSN builds the go-sql-driver/mysql connection string. parseTime is required
// so DATETIME columns scan into time.Time.
func (c *Config) DSN() string {
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=true&loc=%s",
		c.MySQL.User, c.MySQL.Password, c.MySQL.Host, c.MySQL.Port, c.MySQL.DBName,
		url.QueryEscape("Local"))
}

// HTTPAddr is the listen address for the admin console.
func (c *Config) HTTPAddr() string {
	return fmt.Sprintf("%s:%d", c.HTTPHost, c.HTTPPort)
}

// IsAdmin reports whether a Telegram user is a platform administrator.
func (c *Config) IsAdmin(telegramUserID int64) bool {
	for _, id := range c.Admin.TelegramIDs {
		if id == telegramUserID {
			return true
		}
	}
	return false
}
