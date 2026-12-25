package imagehub

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// OpenStore 打开 SQLite 数据库并自动建表。
// 使用 glebarez/sqlite（纯 Go，无需 CGO），Windows 上直接 go run / go build 即可运行。
func OpenStore(dbPath string) (*gorm.DB, error) {
	dbPath = strings.TrimSpace(dbPath)
	if dbPath == "" {
		dbPath = "data/img-hub.db"
	}
	if dbPath != ":memory:" {
		abs, err := filepath.Abs(dbPath)
		if err != nil {
			return nil, fmt.Errorf("数据库路径非法: %w", err)
		}
		dbPath = abs
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("创建数据库目录失败: %w", err)
		}
	}

	dsn := dbPath
	if dbPath != ":memory:" {
		dsn += "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	}
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 失败 (%s): %w", dbPath, err)
	}
	if err := db.AutoMigrate(&User{}, &Account{}, &Repository{}, &Asset{}, &Activity{}, &Setting{}, &EmailCode{}, &WebEvent{}); err != nil {
		return nil, fmt.Errorf("初始化数据库表失败: %w", err)
	}
	admin, err := EnsureAdminUser(db)
	if err != nil {
		return nil, fmt.Errorf("初始化默认管理员失败: %w", err)
	}
	// 历史默认目录前缀 images 已废弃：统一迁移为根目录存储。
	if err := db.Exec("UPDATE imghub_repository SET prefix = '' WHERE prefix = 'images'").Error; err != nil {
		return nil, fmt.Errorf("迁移仓库目录配置失败: %w", err)
	}
	if err := migrateLegacyTables(db, admin.ID); err != nil {
		return nil, fmt.Errorf("迁移旧版数据表失败: %w", err)
	}
	return db, nil
}

// migrateLegacyTables 把旧版无前缀表（accounts/repositories/assets/settings）的数据
// 无损迁入 imghub_ 前缀表，并归属到默认管理员账号，随后移除旧表。
func migrateLegacyTables(db *gorm.DB, adminID uint) error {
	m := db.Migrator()
	if !m.HasTable("accounts") && !m.HasTable("repositories") && !m.HasTable("assets") && !m.HasTable("settings") {
		return nil
	}
	steps := []struct {
		old         string
		new         string
		cols        []string // 目标列
		selectExprs []string // 源列（? 代表 user_id 参数）
	}{
		{
			old: "accounts", new: TableAccount,
			cols:        []string{"id", "user_id", "name", "token", "api_base", "proxy", "proxy_username", "proxy_password", "created_at", "updated_at"},
			selectExprs: []string{"id", "?", "name", "token", "api_base", "proxy", "proxy_username", "proxy_password", "created_at", "updated_at"},
		},
		{
			old: "repositories", new: TableRepository,
			cols:        []string{"id", "user_id", "account_id", "owner", "name", "branch", "prefix", "description", "private", "created_at", "updated_at"},
			selectExprs: []string{"id", "?", "account_id", "owner", "name", "branch", "prefix", "description", "private", "created_at", "updated_at"},
		},
		{
			old: "assets", new: TableAsset,
			cols:        []string{"id", "user_id", "repository_id", "path", "sha256", "blob_sha", "mime_type", "size", "commit_sha", "strategy", "url", "immutable_url", "created_at", "updated_at"},
			selectExprs: []string{"id", "?", "repository_id", "path", "sha256", "blob_sha", "mime_type", "size", "commit_sha", "strategy", "url", "immutable_url", "created_at", "updated_at"},
		},
		{
			old: "settings", new: TableSetting,
			cols:        []string{"key", "value", "updated_at"},
			selectExprs: []string{"key", "value", "updated_at"},
		},
	}
	// 先把所有旧表数据复制完毕，再统一删除旧表；
	// 否则旧 repositories 的外键级联会在删除 accounts 时清空尚未复制的仓库数据。
	for _, s := range steps {
		if !m.HasTable(s.old) {
			continue
		}
		var count int64
		if err := db.Table(s.new).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			continue
		}
		var srcCount int64
		if err := db.Table(s.old).Count(&srcCount).Error; err != nil {
			return err
		}
		if srcCount == 0 {
			continue
		}
		q := fmt.Sprintf("INSERT OR IGNORE INTO %s (%s) SELECT %s FROM %s",
			s.new, strings.Join(s.cols, ","), strings.Join(s.selectExprs, ","), s.old)
		args := make([]interface{}, 0, 1)
		if strings.Contains(strings.Join(s.selectExprs, ","), "?") {
			args = append(args, adminID)
		}
		if err := db.Exec(q, args...).Error; err != nil {
			return fmt.Errorf("%s -> %s: %w", s.old, s.new, err)
		}
	}
	for i := len(steps) - 1; i >= 0; i-- {
		if !m.HasTable(steps[i].old) {
			continue
		}
		if err := db.Exec("DROP TABLE IF EXISTS " + steps[i].old).Error; err != nil {
			return fmt.Errorf("删除旧表 %s: %w", steps[i].old, err)
		}
	}
	return nil
}

func getSetting(db *gorm.DB, key string) string {
	var s Setting
	if err := db.Where("key = ?", key).First(&s).Error; err != nil {
		return ""
	}
	return s.Value
}

func setSetting(db *gorm.DB, key, value string) error {
	return db.Save(&Setting{Key: key, Value: value}).Error
}
