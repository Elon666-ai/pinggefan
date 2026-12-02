package config

import (
	"os"
	"path/filepath"
	"testing"
)

// writeFixture lays out a dir/.env + dir/conf/dishbot.<env>.yml pair.
func writeFixture(t *testing.T, envFile, ymlName, ymlBody string) string {
	t.Helper()
	dir := t.TempDir()

	if envFile != "" {
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(envFile), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	confDir := filepath.Join(dir, "conf")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(confDir, ymlName), []byte(ymlBody), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

const baseYML = `
httpPort: 8090
mysql:
  host: 127.0.0.1
  port: 3306
  user: dbadm
  password: ""
  dbName: dishbot
admin:
  telegramIds: [111]
  baseUrl: "http://127.0.0.1:8090"
`

// clearEnv removes vars that would otherwise leak between test cases, since
// real environment variables intentionally take precedence over .env.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"APP_ENV", "TELEGRAM_BOT_TOKEN", "ADMIN_TELEGRAM_IDS", "MYSQL_PASSWORD",
		"MYSQL_HOST", "MYSQL_PORT", "MYSQL_USER", "MYSQL_DBNAME", "HTTP_PORT",
		"ADMIN_BASE_URL", "REDIS_PASSWORD",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func TestLoadMergesEnvSecrets(t *testing.T) {
	clearEnv(t)
	dir := writeFixture(t,
		"APP_ENV=local\nTELEGRAM_BOT_TOKEN=tok123\nMYSQL_PASSWORD=secret\n",
		"dishbot.local.yml", baseYML)

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}

	if cfg.Telegram.BotToken != "tok123" {
		t.Errorf("bot token 应来自 .env，实际 %q", cfg.Telegram.BotToken)
	}
	if cfg.MySQL.Password != "secret" {
		t.Errorf("数据库密码应来自 .env，实际 %q", cfg.MySQL.Password)
	}
	if cfg.MySQL.DBName != "dishbot" {
		t.Errorf("dbName 应来自 yml，实际 %q", cfg.MySQL.DBName)
	}
	if cfg.Env != "local" {
		t.Errorf("环境名应为 local，实际 %q", cfg.Env)
	}
}

func TestRealEnvBeatsDotEnv(t *testing.T) {
	clearEnv(t)
	dir := writeFixture(t,
		"APP_ENV=local\nTELEGRAM_BOT_TOKEN=from_dotenv\n",
		"dishbot.local.yml", baseYML)

	// a real environment variable must win over the .env value
	t.Setenv("TELEGRAM_BOT_TOKEN", "from_real_env")

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Telegram.BotToken != "from_real_env" {
		t.Errorf("真实环境变量应优先于 .env，实际 %q", cfg.Telegram.BotToken)
	}
}

func TestEnvOverridesYAML(t *testing.T) {
	clearEnv(t)
	dir := writeFixture(t,
		"APP_ENV=local\nTELEGRAM_BOT_TOKEN=tok\nADMIN_TELEGRAM_IDS=201, 202\nHTTP_PORT=9999\n",
		"dishbot.local.yml", baseYML)

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.HTTPPort != 9999 {
		t.Errorf("HTTP_PORT 应覆盖 yml，实际 %d", cfg.HTTPPort)
	}
	if len(cfg.Admin.TelegramIDs) != 2 || cfg.Admin.TelegramIDs[0] != 201 || cfg.Admin.TelegramIDs[1] != 202 {
		t.Errorf("管理员 id 解析错误: %v", cfg.Admin.TelegramIDs)
	}
}

func TestSelectsFileByAppEnv(t *testing.T) {
	clearEnv(t)
	dir := writeFixture(t,
		"APP_ENV=prod\nTELEGRAM_BOT_TOKEN=tok\n",
		"dishbot.prod.yml", baseYML)

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Env != "prod" {
		t.Errorf("应加载 prod 配置，实际 %q", cfg.Env)
	}
}

func TestMissingConfigFileIsReported(t *testing.T) {
	clearEnv(t)
	dir := writeFixture(t, "APP_ENV=staging\nTELEGRAM_BOT_TOKEN=tok\n",
		"dishbot.local.yml", baseYML)

	if _, err := Load(dir); err == nil {
		t.Fatal("缺少对应环境的配置文件时应报错")
	}
}

func TestValidateRequiresToken(t *testing.T) {
	clearEnv(t)
	dir := writeFixture(t, "APP_ENV=local\n", "dishbot.local.yml", baseYML)

	if _, err := Load(dir); err == nil {
		t.Fatal("缺少 bot token 时应报错")
	}
}

func TestValidateRequiresAdmins(t *testing.T) {
	clearEnv(t)
	noAdminYML := `
httpPort: 8090
mysql:
  user: dbadm
  dbName: dishbot
admin:
  telegramIds: []
`
	dir := writeFixture(t, "APP_ENV=local\nTELEGRAM_BOT_TOKEN=tok\n",
		"dishbot.local.yml", noAdminYML)

	if _, err := Load(dir); err == nil {
		t.Fatal("未配置管理员时应报错")
	}
}

func TestRelativeLogDirResolvedAgainstConfigDir(t *testing.T) {
	clearEnv(t)
	ymlWithLog := baseYML + `
log:
  dir: "logs"
  level: "info"
`
	dir := writeFixture(t, "APP_ENV=local\nTELEGRAM_BOT_TOKEN=tok\n",
		"dishbot.local.yml", ymlWithLog)

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}

	want := filepath.Join(dir, "logs")
	if cfg.Log.Dir != want {
		t.Errorf("相对日志目录应基于配置目录解析\n期望 %s\n实际 %s", want, cfg.Log.Dir)
	}
}

func TestAbsoluteLogDirKeptAsIs(t *testing.T) {
	clearEnv(t)
	abs := filepath.Join(t.TempDir(), "abslogs")
	ymlWithLog := baseYML + "\nlog:\n  dir: \"" + filepath.ToSlash(abs) + "\"\n"

	dir := writeFixture(t, "APP_ENV=local\nTELEGRAM_BOT_TOKEN=tok\n",
		"dishbot.local.yml", ymlWithLog)

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if filepath.ToSlash(cfg.Log.Dir) != filepath.ToSlash(abs) {
		t.Errorf("绝对路径不应被改写\n期望 %s\n实际 %s", abs, cfg.Log.Dir)
	}
}

func TestEmptyLogDirStaysEmpty(t *testing.T) {
	clearEnv(t)
	dir := writeFixture(t, "APP_ENV=local\nTELEGRAM_BOT_TOKEN=tok\n",
		"dishbot.local.yml", baseYML)

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Log.Dir != "" {
		t.Errorf("未配置日志目录时应保持为空（仅输出 stderr），实际 %q", cfg.Log.Dir)
	}
}

func TestDSN(t *testing.T) {
	c := &Config{MySQL: MySQLConfig{
		Host: "10.0.0.1", Port: 3307, User: "u", Password: "p", DBName: "d",
	}}
	want := "u:p@tcp(10.0.0.1:3307)/d?charset=utf8mb4&parseTime=true&loc=Local"
	if got := c.DSN(); got != want {
		t.Errorf("DSN 错误\n want %s\n  got %s", want, got)
	}
}

func TestIsAdmin(t *testing.T) {
	c := &Config{Admin: Admin{TelegramIDs: []int64{1, 2}}}
	if !c.IsAdmin(2) {
		t.Error("2 应为管理员")
	}
	if c.IsAdmin(3) {
		t.Error("3 不应为管理员")
	}
}

func TestDotEnvQuotesAndComments(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	body := "# 注释行\n\nexport APP_ENV=local\nTELEGRAM_BOT_TOKEN=\"quoted_tok\"\nMYSQL_USER='single'\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LoadDotEnv(filepath.Join(dir, ".env")); err != nil {
		t.Fatalf("解析 .env 失败: %v", err)
	}

	if got := os.Getenv("TELEGRAM_BOT_TOKEN"); got != "quoted_tok" {
		t.Errorf("双引号应被去除，实际 %q", got)
	}
	if got := os.Getenv("MYSQL_USER"); got != "single" {
		t.Errorf("单引号应被去除，实际 %q", got)
	}
	if got := os.Getenv("APP_ENV"); got != "local" {
		t.Errorf("export 前缀应被忽略，实际 %q", got)
	}
}

func TestLoadDotEnvMissingFileIsOK(t *testing.T) {
	if err := LoadDotEnv(filepath.Join(t.TempDir(), "nonexistent")); err != nil {
		t.Errorf(".env 不存在时不应报错，实际 %v", err)
	}
}
