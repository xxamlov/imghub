package imagehub

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	content := `# 注释
IMG_HUB_TEST_A=alpha
export IMG_HUB_TEST_B="beta value"
IMG_HUB_TEST_C='gamma'
IMG_HUB_TEST_A=should-not-override
`
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	t.Setenv("IMG_HUB_TEST_B", "preset")
	path, err := LoadDotEnv()
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, ".env") {
		t.Fatalf("加载路径错误: %s", path)
	}
	if got := os.Getenv("IMG_HUB_TEST_A"); got != "alpha" {
		t.Fatalf("IMG_HUB_TEST_A = %q", got)
	}
	if got := os.Getenv("IMG_HUB_TEST_B"); got != "preset" {
		t.Fatalf("已有环境变量被覆盖: %q", got)
	}
	if got := os.Getenv("IMG_HUB_TEST_C"); got != "gamma" {
		t.Fatalf("IMG_HUB_TEST_C = %q", got)
	}
}

func TestValidateAndEmptyDatabase(t *testing.T) {
	cfg := Config{
		DBPath:           t.TempDir() + "/test.db",
		MaxBytes:         JSDelivrMaxFileBytes,
		GitDataThreshold: GitHubObjectGetMaxBytes,
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("空数据库应允许启动: %v", err)
	}
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if _, err := svc.GetRepo(context.Background(), GetRepoArgs{}); err == nil || !strings.Contains(err.Error(), "尚未添加 GitHub 账号与仓库") {
		t.Fatalf("空数据库应返回明确提示，实际: %v", err)
	}
	// SQLite 表应已自动创建并持久化
	if err := svc.DB().Exec("INSERT INTO imghub_setting (key, value) VALUES ('k', 'v')").Error; err != nil {
		t.Fatalf("SQLite 表未就绪: %v", err)
	}
}
