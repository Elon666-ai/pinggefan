package logx

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func activeLog(dir string) string { return filepath.Join(dir, logName) }

func archives(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Name() != logName && strings.HasPrefix(e.Name(), archivePrefix) {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestInitWritesToActiveFile(t *testing.T) {
	dir := t.TempDir()
	if err := Init(Config{Dir: dir, Level: "info", MaxSizeMB: 10}); err != nil {
		t.Fatalf("初始化失败: %v", err)
	}
	defer Close()

	Info("测试消息", "key", "value")

	data, err := os.ReadFile(activeLog(dir))
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", logName, err)
	}
	body := string(data)
	if !strings.Contains(body, "测试消息") {
		t.Errorf("日志应包含消息内容，实际: %s", body)
	}
	if !strings.Contains(body, "key=value") {
		t.Errorf("日志应包含结构化字段，实际: %s", body)
	}
}

func TestRotatesWhenExceedingMaxSize(t *testing.T) {
	dir := t.TempDir()
	// 1KB 阈值便于快速触发
	w := &rotatingWriter{dir: dir, maxBytes: 1024, maxFiles: 10}
	if err := w.open(); err != nil {
		t.Fatalf("打开失败: %v", err)
	}
	defer w.Close()

	line := []byte(strings.Repeat("x", 200) + "\n")
	for i := 0; i < 10; i++ {
		if _, err := w.Write(line); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}

	got := archives(t, dir)
	if len(got) == 0 {
		t.Fatal("超过阈值后应产生归档文件")
	}
	t.Logf("产生 %d 个归档: %v", len(got), got)

	// 活动文件必须存在且不超过阈值
	fi, err := os.Stat(activeLog(dir))
	if err != nil {
		t.Fatalf("活动日志应存在: %v", err)
	}
	if fi.Size() > 1024 {
		t.Errorf("活动日志不应超过阈值，实际 %d 字节", fi.Size())
	}
}

func TestNoRotationBelowThreshold(t *testing.T) {
	dir := t.TempDir()
	w := &rotatingWriter{dir: dir, maxBytes: 10 * 1024 * 1024}
	if err := w.open(); err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	for i := 0; i < 50; i++ {
		if _, err := w.Write([]byte("短日志行\n")); err != nil {
			t.Fatal(err)
		}
	}
	if got := archives(t, dir); len(got) != 0 {
		t.Errorf("未超阈值不应切分，却产生了 %v", got)
	}
}

// 单条日志必须完整落在一个文件里，不能被切分截断
func TestRecordNotSplitAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	w := &rotatingWriter{dir: dir, maxBytes: 500, maxFiles: 10}
	if err := w.open(); err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	marker := "完整记录标记-" + strings.Repeat("A", 300) + "\n"
	for i := 0; i < 5; i++ {
		if _, err := w.Write([]byte(marker)); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()

	// 每个文件里 marker 都应完整出现，不能有半截
	files := append(archives(t, dir), logName)
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		body := string(data)
		if body == "" {
			continue
		}
		count := strings.Count(body, marker)
		lines := strings.Count(body, "\n")
		if count != lines {
			t.Errorf("%s 中记录被截断：完整记录 %d 条，但有 %d 个换行", name, count, lines)
		}
	}
}

// 重启后应续写同一文件，而不是重置大小判断
func TestReopenPreservesSize(t *testing.T) {
	dir := t.TempDir()

	w1 := &rotatingWriter{dir: dir, maxBytes: 1024}
	if err := w1.open(); err != nil {
		t.Fatal(err)
	}
	if _, err := w1.Write([]byte(strings.Repeat("y", 600) + "\n")); err != nil {
		t.Fatal(err)
	}
	w1.Close()

	// 模拟重启
	w2 := &rotatingWriter{dir: dir, maxBytes: 1024, maxFiles: 10}
	if err := w2.open(); err != nil {
		t.Fatal(err)
	}
	defer w2.Close()

	if w2.size != 601 {
		t.Errorf("重启后应识别已有大小 601，实际 %d", w2.size)
	}
	// 再写 600 字节即超过 1024，应触发切分
	if _, err := w2.Write([]byte(strings.Repeat("z", 600) + "\n")); err != nil {
		t.Fatal(err)
	}
	if got := archives(t, dir); len(got) == 0 {
		t.Error("重启后累计超过阈值应切分")
	}
}

func TestPruneKeepsNewestArchives(t *testing.T) {
	dir := t.TempDir()

	// 造 5 个归档，名字里的时间戳保证字典序即时间序
	for i := 1; i <= 5; i++ {
		name := fmt.Sprintf("%s2026010%d-120000%s", archivePrefix, i, archiveSuffix)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	// 无关文件不应被删
	other := filepath.Join(dir, "other.log")
	if err := os.WriteFile(other, []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}

	w := &rotatingWriter{dir: dir, maxFiles: 3}
	w.prune()

	got := archives(t, dir)
	if len(got) != 3 {
		t.Fatalf("应保留 3 个归档，实际 %d 个: %v", len(got), got)
	}
	// 保留的应是最新的三个
	for _, want := range []string{"dishbot-20260103-120000.log", "dishbot-20260104-120000.log", "dishbot-20260105-120000.log"} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("应保留较新的 %s", want)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("非日志文件不应被删除")
	}
}

func TestPruneDisabledWhenMaxFilesZero(t *testing.T) {
	dir := t.TempDir()
	for i := 1; i <= 3; i++ {
		name := fmt.Sprintf("%s2026010%d-120000%s", archivePrefix, i, archiveSuffix)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
	}

	w := &rotatingWriter{dir: dir, maxFiles: 0}
	w.prune()

	if got := archives(t, dir); len(got) != 3 {
		t.Errorf("maxFiles=0 时不应清理，实际剩 %d 个", len(got))
	}
}

func TestDefaultMaxSizeIs10MB(t *testing.T) {
	dir := t.TempDir()
	if err := Init(Config{Dir: dir, Level: "info"}); err != nil { // 不设 MaxSizeMB
		t.Fatal(err)
	}
	defer Close()

	if currentWriter.maxBytes != 10*1024*1024 {
		t.Errorf("默认阈值应为 10MB，实际 %d 字节", currentWriter.maxBytes)
	}
}

func TestLevelFiltering(t *testing.T) {
	dir := t.TempDir()
	if err := Init(Config{Dir: dir, Level: "warn"}); err != nil {
		t.Fatal(err)
	}
	defer Close()

	Info("这条不该出现")
	Warn("这条应该出现")

	data, _ := os.ReadFile(activeLog(dir))
	body := string(data)
	if strings.Contains(body, "这条不该出现") {
		t.Error("warn 级别不应记录 info 日志")
	}
	if !strings.Contains(body, "这条应该出现") {
		t.Error("warn 日志应被记录")
	}
}

func TestJSONFormat(t *testing.T) {
	dir := t.TempDir()
	if err := Init(Config{Dir: dir, Level: "info", JSON: true}); err != nil {
		t.Fatal(err)
	}
	defer Close()

	Info("json测试", "n", 42)

	data, _ := os.ReadFile(activeLog(dir))
	body := string(data)
	if !strings.Contains(body, `"msg":"json测试"`) {
		t.Errorf("应为 JSON 格式，实际: %s", body)
	}
	if !strings.Contains(body, `"n":42`) {
		t.Errorf("数值字段应保持类型，实际: %s", body)
	}
}

func TestNoDirFallsBackToStderr(t *testing.T) {
	if err := Init(Config{Level: "info"}); err != nil {
		t.Fatalf("无目录时初始化应成功: %v", err)
	}
	Info("输出到 stderr")
	if err := Close(); err != nil {
		t.Errorf("关闭不应报错: %v", err)
	}
}

func TestParseLevel(t *testing.T) {
	cases := map[string]string{
		"debug": "DEBUG", "info": "INFO", "warn": "WARN",
		"warning": "WARN", "error": "ERROR", "": "INFO", "乱写": "INFO",
	}
	for in, want := range cases {
		if got := parseLevel(in).String(); got != want {
			t.Errorf("parseLevel(%q) = %s，期望 %s", in, got, want)
		}
	}
}
