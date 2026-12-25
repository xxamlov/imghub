package imagehub

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestTablePrefixAndDefaultAdmin(t *testing.T) {
	for _, tc := range []struct {
		table string
		want  string
	}{
		{User{}.TableName(), "imghub_user"},
		{Account{}.TableName(), "imghub_account"},
		{Repository{}.TableName(), "imghub_repository"},
		{Asset{}.TableName(), "imghub_asset"},
		{Setting{}.TableName(), "imghub_setting"},
	} {
		if tc.table != tc.want {
			t.Fatalf("表名异常: got %s, want %s", tc.table, tc.want)
		}
	}

	cfg := testServiceConfig(t)
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	for _, table := range []string{"imghub_user", "imghub_account", "imghub_repository", "imghub_asset", "imghub_setting"} {
		if !svc.DB().Migrator().HasTable(table) {
			t.Fatalf("缺少表 %s", table)
		}
	}

	u, err := svc.AuthenticateUser(DefaultAdminUsername, DefaultAdminPassword)
	if err != nil {
		t.Fatalf("默认管理员认证失败: %v", err)
	}
	if !u.IsAdmin || u.MCPToken != DefaultMCPToken() || !strings.HasPrefix(u.MCPToken, "imghub_") {
		t.Fatalf("默认管理员属性异常: %+v", u)
	}
	byToken, err := svc.UserByMCPToken(u.MCPToken)
	if err != nil || byToken.ID != u.ID {
		t.Fatalf("MCP Token 查询失败: %v %+v", err, byToken)
	}
	if VerifySessionToken(SignSessionToken(u.ID, 3600000000000)) != u.ID {
		t.Fatal("会话令牌校验失败")
	}
}

// 密码登录同时支持系统账号名与已绑定邮箱（忽略大小写）。
func TestAuthenticateUserByUsernameOrEmail(t *testing.T) {
	svc, err := NewService(testServiceConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	view, err := svc.CreateSystemUser(CreateUserArgs{Username: "alice", Password: "secret123", Email: "Alice@Example.com"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alice", "alice@example.com", "ALICE@EXAMPLE.COM"} {
		u, err := svc.AuthenticateUser(id, "secret123")
		if err != nil || u.ID != view.ID {
			t.Fatalf("使用 %q 登录失败: %v %+v", id, err, u)
		}
	}
	if _, err := svc.AuthenticateUser("alice@example.com", "wrong"); err == nil {
		t.Fatal("错误密码不应通过邮箱登录")
	}
	// 同一邮箱不可重复绑定
	if _, err := svc.CreateSystemUser(CreateUserArgs{Username: "alice2", Password: "secret123", Email: "alice@example.com"}); err == nil {
		t.Fatal("重复邮箱应被拒绝")
	}
	email := "alice3@example.com"
	if _, err := svc.UpdateSystemUser(UpdateUserArgs{ID: view.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AuthenticateUser("alice@example.com", "secret123"); err == nil {
		t.Fatal("解绑旧邮箱后仍可登录")
	}
	if u, err := svc.AuthenticateUser("alice3@example.com", "secret123"); err != nil || u.ID != view.ID {
		t.Fatalf("新绑定邮箱登录失败: %v", err)
	}
}

func TestLegacyTablesMigration(t *testing.T) {
	cfg := testServiceConfig(t)
	db, err := gorm.Open(sqlite.Open(cfg.DBPath), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟旧版无前缀表与已有数据
	stmts := []string{
		`CREATE TABLE accounts (id integer primary key, name text, token text, api_base text, proxy text, proxy_username text, proxy_password text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE repositories (id integer primary key, account_id integer references accounts(id) on delete cascade, owner text, name text, branch text, prefix text, description text, private numeric, created_at datetime, updated_at datetime)`,
		`CREATE TABLE assets (id integer primary key, repository_id integer, path text, sha256 text, blob_sha text, mime_type text, size integer, commit_sha text, strategy text, url text, immutable_url text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE settings (key text primary key, value text, updated_at datetime)`,
		`INSERT INTO accounts (id, name, token, api_base) VALUES (1, 'octocat', 'old-token', 'https://api.github.com')`,
		`INSERT INTO repositories (id, account_id, owner, name, branch, prefix, private) VALUES (1, 1, 'octocat', 'pics', 'main', 'images', 0)`,
		`INSERT INTO settings (key, value) VALUES ('proxy_enabled', 'true')`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("初始化旧表失败 %s: %v", stmt, err)
		}
	}
	sqlDB, _ := db.DB()
	_ = sqlDB.Close()

	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	admin, err := svc.DefaultAdmin()
	if err != nil {
		t.Fatal(err)
	}
	accs, err := svc.ListAccounts(WithUserID(context.Background(), admin.ID))
	if err != nil || len(accs) != 1 || accs[0].Name != "octocat" {
		t.Fatalf("旧账号未迁移: %v %+v", err, accs)
	}
	repos, err := svc.ListRepositories(WithUserID(context.Background(), admin.ID))
	if err != nil || len(repos) != 1 || repos[0].FullName != "octocat/pics" || repos[0].Branch != "main" {
		t.Fatalf("旧仓库未迁移: %v %+v", err, repos)
	}
	if !strings.Contains(repos[0].CDNBase, "/gh/octocat/pics@main") {
		t.Fatalf("旧仓库 CDN 基址异常: %s", repos[0].CDNBase)
	}
	for _, old := range []string{"accounts", "repositories", "assets", "settings"} {
		if svc.DB().Migrator().HasTable(old) {
			t.Fatalf("旧表 %s 未移除", old)
		}
	}
	if !svc.ProxyEnabled() {
		t.Fatal("旧设置未迁移")
	}
}
