package imagehub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ---------- 账号与仓库管理入参 ----------

type CreateAccountArgs struct {
	Name          string `json:"name" jsonschema:"required,description=账号名称（本地唯一标识，如 work / personal）"`
	Token         string `json:"token" jsonschema:"required,description=GitHub PAT，需要 repo Contents 读写权限"`
	APIBase       string `json:"api_base,omitempty" jsonschema:"description=可选：GitHub API 地址，默认 https://api.github.com"`
	Proxy         string `json:"proxy,omitempty" jsonschema:"description=可选：该账号专用代理（http/https/socks5/socks5h）"`
	ProxyUsername string `json:"proxy_username,omitempty" jsonschema:"description=可选：代理用户名"`
	ProxyPassword string `json:"proxy_password,omitempty" jsonschema:"description=可选：代理密码"`
}

type UpdateAccountArgs struct {
	ID            uint   `json:"id" jsonschema:"required,description=账号 ID"`
	Name          string `json:"name,omitempty" jsonschema:"description=新名称"`
	Token         string `json:"token,omitempty" jsonschema:"description=新 Token；留空表示不修改"`
	APIBase       string `json:"api_base,omitempty" jsonschema:"description=新 API 地址"`
	Proxy         string `json:"proxy,omitempty" jsonschema:"description=新代理；留空表示清除代理"`
	ProxyUsername string `json:"proxy_username,omitempty" jsonschema:"description=代理用户名"`
	ProxyPassword string `json:"proxy_password,omitempty" jsonschema:"description=代理密码"`
}

type CreateRepositoryArgs struct {
	AccountID   uint   `json:"account_id,omitempty" jsonschema:"description=可选：归属账号 ID；留空使用当前激活账号"`
	URL         string `json:"url,omitempty" jsonschema:"description=GitHub 仓库地址，如 https://github.com/owner/repo；与 owner/name 二选一"`
	Owner       string `json:"owner,omitempty" jsonschema:"description=GitHub 仓库 Owner（用户名或组织名）；可与 name 配合代替 url"`
	Name        string `json:"name,omitempty" jsonschema:"description=仓库名；可与 owner 配合代替 url"`
	Branch      string `json:"branch,omitempty" jsonschema:"description=可选：分支；留空或 auto 时自动读取 GitHub 默认分支"`
	Description string `json:"description,omitempty" jsonschema:"description=备注说明"`
	Private     bool   `json:"private,omitempty" jsonschema:"description=是否私有仓库（jsDelivr 无法分发私有仓库）"`
	Activate    bool   `json:"activate,omitempty" jsonschema:"description=是否立即设为当前仓库（首个仓库自动激活）"`
}

type UpdateRepositoryArgs struct {
	ID          uint   `json:"id" jsonschema:"required,description=仓库 ID"`
	URL         string `json:"url,omitempty" jsonschema:"description=可选：GitHub 仓库地址，解析后覆盖 owner/name"`
	Owner       string `json:"owner,omitempty" jsonschema:"description=新 Owner"`
	Name        string `json:"name,omitempty" jsonschema:"description=新仓库名"`
	Branch      string `json:"branch,omitempty" jsonschema:"description=新分支；传 auto 自动读取 GitHub 默认分支"`
	Description string `json:"description,omitempty" jsonschema:"description=新备注"`
	AccountID   uint   `json:"account_id,omitempty" jsonschema:"description=可选：改绑到其它账号"`
}

type ListAssetsArgs struct {
	RepositoryID uint   `json:"repository_id,omitempty" jsonschema:"description=Optional repository ID to filter by"`
	AccountID    uint   `json:"account_id,omitempty" jsonschema:"description=Optional account ID to filter by"`
	SHA256       string `json:"sha256,omitempty" jsonschema:"description=Optional SHA-256 hash to filter by"`
	Limit        int    `json:"limit,omitempty" jsonschema:"description=Maximum number of results (default 100, max 500)"`
}

// ---------- GitHub 远程操作入参 ----------

type ListReposArgs struct {
	AccountID    uint   `json:"account_id,omitempty" jsonschema:"description=可选：使用哪个 GitHub 账号的 Token；留空使用当前仓库所属账号"`
	RepositoryID uint   `json:"repository_id,omitempty" jsonschema:"description=可选：按已登记仓库所属账号查询"`
	Visibility   string `json:"visibility,omitempty" jsonschema:"description=仓库可见性过滤：all/public/private"`
	Sort         string `json:"sort,omitempty" jsonschema:"description=排序：created/updated/pushed/full_name"`
	PerPage      int    `json:"per_page,omitempty" jsonschema:"description=每页数量，默认 30，最大 100"`
	Page         int    `json:"page,omitempty" jsonschema:"description=页码，默认 1"`
	Proxy        string `json:"proxy,omitempty" jsonschema:"description=可选：本次请求使用的代理地址"`
}

// ListBranchesArgs 用于列出已登记仓库的分支（Web 文件浏览器标签页）。
type ListBranchesArgs struct {
	RepositoryID uint
	AccountID    uint
	Owner        string
	Repo         string
	Proxy        string
}

type CreateRepoArgs struct {
	AccountID   uint   `json:"account_id,omitempty" jsonschema:"description=可选：在哪个 GitHub 账号下创建；留空使用当前账号"`
	Name        string `json:"name" jsonschema:"required,description=新仓库名称"`
	Description string `json:"description,omitempty" jsonschema:"description=仓库描述"`
	Owner       string `json:"owner,omitempty" jsonschema:"description=可选：组织名；留空则在当前用户下创建"`
	Private     bool   `json:"private,omitempty" jsonschema:"description=是否私有仓库；公开图床请保持 false"`
	AutoInit    bool   `json:"auto_init,omitempty" jsonschema:"description=是否初始化 README 与默认分支；默认 true"`
	Proxy       string `json:"proxy,omitempty" jsonschema:"description=可选：本次请求使用的代理地址"`
}

type GetRepoArgs struct {
	AccountID    uint   `json:"account_id,omitempty" jsonschema:"description=Optional account ID"`
	RepositoryID uint   `json:"repository_id,omitempty" jsonschema:"description=Optional registered repository ID"`
	Owner        string `json:"owner,omitempty" jsonschema:"description=Optional repository owner"`
	Repo         string `json:"repo,omitempty" jsonschema:"description=Optional repository name"`
	Proxy        string `json:"proxy,omitempty" jsonschema:"description=Optional proxy URL for this request"`
}

type ListFilesArgs struct {
	AccountID    uint   `json:"account_id,omitempty" jsonschema:"description=Optional account ID"`
	RepositoryID uint   `json:"repository_id,omitempty" jsonschema:"description=Optional registered repository ID"`
	Path         string `json:"path,omitempty" jsonschema:"description=Directory path in the repository; omit for root"`
	Ref          string `json:"ref,omitempty" jsonschema:"description=Optional branch or tag; defaults to the repository default branch"`
	Owner        string `json:"owner,omitempty" jsonschema:"description=Optional repository owner"`
	Repo         string `json:"repo,omitempty" jsonschema:"description=Optional repository name"`
	Proxy        string `json:"proxy,omitempty" jsonschema:"description=Optional proxy URL for this request"`
}

// CreateDirectoryArgs 用于在仓库中创建目录（GitHub 不存空目录，写入 .gitkeep 占位文件）。
type CreateDirectoryArgs struct {
	AccountID    uint   `json:"account_id,omitempty" jsonschema:"description=Optional account ID"`
	RepositoryID uint   `json:"repository_id,omitempty" jsonschema:"description=Optional registered repository ID"`
	Path         string `json:"path" jsonschema:"required,description=Directory path to create, e.g. blog/2026"`
	Ref          string `json:"ref,omitempty" jsonschema:"description=Optional branch; defaults to the repository default branch"`
	Owner        string `json:"owner,omitempty" jsonschema:"description=Optional repository owner"`
	Repo         string `json:"repo,omitempty" jsonschema:"description=Optional repository name"`
	Proxy        string `json:"proxy,omitempty" jsonschema:"description=Optional proxy URL for this request"`
}

type DeleteFileArgs struct {
	AccountID    uint   `json:"account_id,omitempty" jsonschema:"description=Optional account ID"`
	RepositoryID uint   `json:"repository_id,omitempty" jsonschema:"description=Optional registered repository ID"`
	Path         string `json:"path" jsonschema:"required,description=Full path of the file to delete"`
	Message      string `json:"message,omitempty" jsonschema:"description=Optional commit message"`
	Ref          string `json:"ref,omitempty" jsonschema:"description=Optional branch; defaults to the repository default branch"`
	Owner        string `json:"owner,omitempty" jsonschema:"description=Optional repository owner"`
	Repo         string `json:"repo,omitempty" jsonschema:"description=Optional repository name"`
	Proxy        string `json:"proxy,omitempty" jsonschema:"description=Optional proxy URL for this request"`
}

type DeleteDirectoryArgs struct {
	AccountID    uint   `json:"account_id,omitempty" jsonschema:"description=可选：指定账号 ID"`
	RepositoryID uint   `json:"repository_id,omitempty" jsonschema:"description=可选：指定已登记仓库 ID"`
	Path         string `json:"path" jsonschema:"required,description=要删除的目录路径，连同其下所有文件一起删除"`
	Message      string `json:"message,omitempty" jsonschema:"description=可选：提交信息"`
	Ref          string `json:"ref,omitempty" jsonschema:"description=可选：分支；留空使用仓库默认分支"`
	Owner        string `json:"owner,omitempty" jsonschema:"description=可选：仓库 Owner；留空使用当前仓库"`
	Repo         string `json:"repo,omitempty" jsonschema:"description=可选：仓库名；留空使用当前仓库"`
	Proxy        string `json:"proxy,omitempty" jsonschema:"description=可选：本次请求使用的代理地址"`
}

type GetImageURLArgs struct {
	AccountID    uint   `json:"account_id,omitempty" jsonschema:"description=Optional account ID"`
	RepositoryID uint   `json:"repository_id,omitempty" jsonschema:"description=Optional registered repository ID"`
	SHA256       string `json:"sha256,omitempty" jsonschema:"description=SHA-256 hex hash of the content; provide either sha256 or path"`
	Path         string `json:"path,omitempty" jsonschema:"description=Full path of the file in the repository; provide either sha256 or path"`
	Ext          string `json:"ext,omitempty" jsonschema:"description=File extension used with sha256 (default png)"`
	Ref          string `json:"ref,omitempty" jsonschema:"description=Optional branch or commit; defaults to the repository default branch"`
	Owner        string `json:"owner,omitempty" jsonschema:"description=Optional repository owner"`
	Repo         string `json:"repo,omitempty" jsonschema:"description=Optional repository name"`
}

type ImageURLResult struct {
	URL    string `json:"url"`
	Path   string `json:"path"`
	Owner  string `json:"owner"`
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
}

// ---------- Service ----------

type userIDKey struct{}

// WithUserID 将当前系统账号 ID 写入上下文，供 Service 层做数据隔离。
func WithUserID(ctx context.Context, userID uint) context.Context {
	return context.WithValue(ctx, userIDKey{}, userID)
}

// UserIDFromContext 读取上下文中的系统账号 ID（0 表示未指定）。
func UserIDFromContext(ctx context.Context) uint {
	if ctx == nil {
		return 0
	}
	v, _ := ctx.Value(userIDKey{}).(uint)
	return v
}

// Service 是多账号图床与仓库管理的业务入口，供 MCP 工具、Web 界面与测试共用。
type branchCacheEntry struct {
	branch string
	at     time.Time
}

type Service struct {
	cfg          Config
	db           *gorm.DB
	mu           sync.RWMutex
	clients      map[string]*GitHubClient  // accountID:cdnBase -> 已缓存的 API 客户端
	branchCache  map[uint]branchCacheEntry // repositoryID -> 远端默认分支（短时缓存，避免每次浏览都调 GitHub）
	concurrency  int                       // 转换任务最大并发数
	transformSem chan struct{}             // 限制同时执行的格式转换/缩略图生成任务数
	analytics    *analyticsTracker         // 匿名访问统计（异步批量写入）
}

func NewService(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	db, err := OpenStore(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	return NewServiceWithDB(cfg, db), nil
}

// NewServiceWithDB 允许注入已打开的 GORM 连接（测试使用内存库）。
func NewServiceWithDB(cfg Config, db *gorm.DB) *Service {
	s := &Service{
		cfg: cfg, db: db,
		clients:     make(map[string]*GitHubClient),
		branchCache: make(map[uint]branchCacheEntry),
	}
	s.concurrency = s.ConvertConcurrency()
	s.transformSem = make(chan struct{}, s.concurrency)
	s.analytics = newAnalyticsTracker(db)
	return s
}

func (s *Service) DB() *gorm.DB   { return s.db }
func (s *Service) Config() Config { return s.cfg }

func scopeDB(db *gorm.DB, ctx context.Context) *gorm.DB {
	if uid := UserIDFromContext(ctx); uid != 0 {
		return db.Where("user_id = ?", uid)
	}
	return db
}

// CDNBase 返回服务级默认 jsDelivr（或镜像）基址。
func (s *Service) CDNBase() string {
	return s.CDNBaseForContext(context.Background())
}

// CDNBaseForContext 返回当前系统账号专属的 CDN 镜像；未设置时回退到全局配置。
func (s *Service) CDNBaseForContext(ctx context.Context) string {
	if uid := UserIDFromContext(ctx); uid != 0 {
		var u User
		if err := s.db.First(&u, uid).Error; err == nil && strings.TrimSpace(u.CDNBase) != "" {
			return strings.TrimRight(strings.TrimSpace(u.CDNBase), "/")
		}
	}
	if v := strings.TrimSpace(getSetting(s.db, SettingCDNBase)); v != "" {
		return strings.TrimRight(v, "/")
	}
	return strings.TrimRight(s.cfg.JSDelivrBase, "/")
}

func validateCDNBase(raw string) (string, error) {
	base := strings.TrimSpace(raw)
	if base == "" {
		return "", fmt.Errorf("CDN 基址不能为空")
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("CDN 基址必须是 http(s)://host 形式的地址")
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

// SetCDNBase 保存当前系统账号的 CDN 基址（未指定系统账号时写入全局设置），并清理客户端缓存。
func (s *Service) SetCDNBase(ctx context.Context, raw string) (string, error) {
	base, err := validateCDNBase(raw)
	if err != nil {
		return "", err
	}
	if uid := UserIDFromContext(ctx); uid != 0 {
		var u User
		if err := s.db.First(&u, uid).Error; err != nil {
			return "", fmt.Errorf("系统账号不存在")
		}
		u.CDNBase = base
		if err := s.db.Save(&u).Error; err != nil {
			return "", err
		}
	} else if err := setSetting(s.db, SettingCDNBase, base); err != nil {
		return "", err
	}
	s.mu.Lock()
	s.clients = make(map[string]*GitHubClient)
	s.mu.Unlock()
	return base, nil
}

// SetUserViewMode 保存指定系统账号的预览模式（缩略图/列表）。
func (s *Service) SetUserViewMode(userID uint, mode string) error {
	if mode != "list" && mode != "grid" {
		return fmt.Errorf("预览模式只能是 list 或 grid")
	}
	return s.db.Model(&User{}).Where("id = ?", userID).Update("view_mode", mode).Error
}

// ConvertConcurrency 返回转换任务最大并发数（1~32，默认 4）。
func (s *Service) ConvertConcurrency() int {
	v := strings.TrimSpace(getSetting(s.db, SettingConvertConcurrency))
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 4
	}
	if n > 32 {
		return 32
	}
	return n
}

// SetConvertConcurrency 持久化并即时调整转换任务并发池大小。
func (s *Service) SetConvertConcurrency(n int) error {
	if n < 1 || n > 32 {
		return fmt.Errorf("转换并发数需在 1 ~ 32 之间")
	}
	if err := setSetting(s.db, SettingConvertConcurrency, strconv.Itoa(n)); err != nil {
		return err
	}
	s.mu.Lock()
	s.concurrency = n
	s.transformSem = make(chan struct{}, n)
	s.mu.Unlock()
	return nil
}

// ClientTransform 返回是否开启 Web 端浏览器格式处理（默认关闭；仅影响 Web，不影响 MCP）。
func (s *Service) ClientTransform() bool {
	return strings.EqualFold(strings.TrimSpace(getSetting(s.db, SettingClientTransform)), "true")
}

// SetClientTransform 持久化 Web 端浏览器格式处理开关。
func (s *Service) SetClientTransform(enabled bool) error {
	return setSetting(s.db, SettingClientTransform, strconv.FormatBool(enabled))
}

// MaxBytes 返回当前生效的单文件上限：后台设置优先，未设置时回退到启动配置 IMG_HUB_MAX_BYTES。
func (s *Service) MaxBytes() int64 {
	v := strings.TrimSpace(getSetting(s.db, SettingMaxBytes))
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 || n > GitHubContentsMaxBytes {
		return s.cfg.MaxBytes
	}
	return n
}

// SetMaxBytes 持久化服务级单文件上限（1 ~ 100 MB），仅管理员可调用。
func (s *Service) SetMaxBytes(n int64) error {
	if n < 1 || n > GitHubContentsMaxBytes {
		return fmt.Errorf("单文件上限需在 1 ~ %d MB 之间", GitHubContentsMaxBytes>>20)
	}
	return setSetting(s.db, SettingMaxBytes, strconv.FormatInt(n, 10))
}

// TransformConfigForContext 返回当前系统账号的格式转换与缩略图配置。
func (s *Service) TransformConfigForContext(ctx context.Context) TransformConfig {
	cfg := DefaultTransformConfig()
	if uid := UserIDFromContext(ctx); uid != 0 {
		var u User
		if err := s.db.First(&u, uid).Error; err == nil {
			cfg.ConvertFormat = u.ConvertFormat
			cfg.ThumbEnabled = u.ThumbEnabled
			if u.ThumbMaxWidth != 0 {
				cfg.ThumbMaxWidth = u.ThumbMaxWidth
			}
			if u.ThumbMaxHeight != 0 {
				cfg.ThumbMaxHeight = u.ThumbMaxHeight
			}
			if u.ThumbFit != "" {
				cfg.ThumbFit = u.ThumbFit
			}
		}
	}
	return cfg.normalize()
}

// SetTransformConfig 保存当前系统账号的格式转换与缩略图配置。
func (s *Service) SetTransformConfig(ctx context.Context, cfg TransformConfig) error {
	cfg = cfg.normalize()
	uid := UserIDFromContext(ctx)
	if uid == 0 {
		return fmt.Errorf("请先登录系统账号")
	}
	return s.db.Model(&User{}).Where("id = ?", uid).Updates(map[string]interface{}{
		"convert_format":   cfg.ConvertFormat,
		"thumb_enabled":    cfg.ThumbEnabled,
		"thumb_max_width":  cfg.ThumbMaxWidth,
		"thumb_max_height": cfg.ThumbMaxHeight,
		"thumb_fit":        cfg.ThumbFit,
	}).Error
}

// runTransform 在并发池中执行图片转换/缩略图生成，避免大批量转换占满 CPU 与内存。
func (s *Service) runTransform(ctx context.Context, fn func() (TransformResult, error)) (TransformResult, error) {
	s.mu.RLock()
	sem := s.transformSem
	s.mu.RUnlock()
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return TransformResult{}, ctx.Err()
	}
	return fn()
}

// AccountMode 返回是否启用多系统账号模式（启用后 Web 必须登录）。
func (s *Service) AccountMode() bool {
	v := strings.TrimSpace(getSetting(s.db, SettingAccountMode))
	return strings.EqualFold(v, "true") || v == "1"
}

// SetAccountMode 持久化账号模式开关。
func (s *Service) SetAccountMode(_ context.Context, enabled bool) error {
	return setSetting(s.db, SettingAccountMode, strconv.FormatBool(enabled))
}

// ProxyEnabled 返回全局代理总开关；未显式设置时默认启用（保持既有代理配置行为）。
func (s *Service) ProxyEnabled() bool {
	if v := strings.TrimSpace(getSetting(s.db, SettingProxyEnabled)); v != "" {
		return strings.EqualFold(v, "true") || v == "1"
	}
	return true
}

// SetProxyEnabled 持久化代理总开关，立即对所有账号的 GitHub 请求生效。
func (s *Service) SetProxyEnabled(_ context.Context, enabled bool) error {
	return setSetting(s.db, SettingProxyEnabled, strconv.FormatBool(enabled))
}

// Close 关闭 SQLite 连接（Windows 上必须关闭，否则数据库文件被占用）。
func (s *Service) Close() error {
	s.analytics.Close()
	if s.db == nil {
		return nil
	}
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

func (s *Service) clientFor(acc Account, cdnBase string) *GitHubClient {
	key := fmt.Sprintf("%d:%s", acc.ID, cdnBase)
	s.mu.RLock()
	if c, ok := s.clients[key]; ok {
		s.mu.RUnlock()
		return c
	}
	s.mu.RUnlock()

	proxy := acc.Proxy
	if proxy == "" {
		proxy = s.cfg.ProxyURL
	}
	proxyUser, proxyPass := acc.ProxyUsername, acc.ProxyPassword
	if proxyUser == "" {
		proxyUser, proxyPass = s.cfg.ProxyUsername, s.cfg.ProxyPassword
	}
	c := NewGitHubClient(AccountConfig{
		Token:            acc.Token,
		APIBase:          acc.APIBase,
		ProxyURL:         proxy,
		ProxyUsername:    proxyUser,
		ProxyPassword:    proxyPass,
		JSDelivrBase:     cdnBase,
		CommitterName:    s.cfg.CommitterName,
		CommitterEmail:   s.cfg.CommitterEmail,
		HTTPTimeout:      s.cfg.HTTPTimeout,
		GitDataThreshold: s.cfg.GitDataThreshold,
		ProxyEnabled:     s.ProxyEnabled,
	})
	s.mu.Lock()
	if s.clients == nil {
		s.clients = make(map[string]*GitHubClient)
	}
	s.clients[key] = c
	s.mu.Unlock()
	return c
}

func (s *Service) invalidateClient(accountID uint) {
	s.mu.Lock()
	for k := range s.clients {
		if strings.HasPrefix(k, fmt.Sprintf("%d:", accountID)) {
			delete(s.clients, k)
		}
	}
	s.mu.Unlock()
}

// ---------- 账号 CRUD ----------

func accountView(acc Account, repoCount int64) AccountView {
	return AccountView{
		ID:              acc.ID,
		Name:            acc.Name,
		HasToken:        acc.Token != "",
		APIBase:         acc.APIBase,
		Proxy:           ProxySummary(acc.Proxy),
		ProxySummary:    ProxySummary(acc.Proxy),
		RepositoryCount: repoCount,
		CreatedAt:       acc.CreatedAt,
		UpdatedAt:       acc.UpdatedAt,
	}
}

func (s *Service) ListAccounts(ctx context.Context) ([]AccountView, error) {
	var accounts []Account
	if err := scopeDB(s.db.Order("id asc"), ctx).Find(&accounts).Error; err != nil {
		return nil, err
	}
	out := make([]AccountView, 0, len(accounts))
	for _, acc := range accounts {
		var n int64
		_ = s.db.Model(&Repository{}).Where("account_id = ?", acc.ID).Count(&n).Error
		out = append(out, accountView(acc, n))
	}
	return out, nil
}

func (s *Service) CreateAccount(ctx context.Context, args CreateAccountArgs) (AccountView, error) {
	name := strings.TrimSpace(args.Name)
	token := strings.TrimSpace(args.Token)
	if name == "" {
		return AccountView{}, fmt.Errorf("账号名称不能为空")
	}
	if token == "" {
		return AccountView{}, fmt.Errorf("GitHub Token 不能为空")
	}
	apiBase := strings.TrimSpace(args.APIBase)
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	proxy := strings.TrimSpace(args.Proxy)
	if proxy != "" {
		if _, err := ParseProxy(proxy, args.ProxyUsername, args.ProxyPassword); err != nil {
			return AccountView{}, err
		}
	}
	acc := Account{
		UserID: UserIDFromContext(ctx),
		Name:   name, Token: token, APIBase: apiBase, Proxy: proxy,
		ProxyUsername: args.ProxyUsername, ProxyPassword: args.ProxyPassword,
	}
	if err := s.db.Create(&acc).Error; err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return AccountView{}, fmt.Errorf("账号名称 %q 已存在", name)
		}
		return AccountView{}, err
	}
	return accountView(acc, 0), nil
}

func (s *Service) UpdateAccount(ctx context.Context, args UpdateAccountArgs) (AccountView, error) {
	if args.ID == 0 {
		return AccountView{}, fmt.Errorf("账号 ID 不能为空")
	}
	var acc Account
	if err := scopeDB(s.db, ctx).First(&acc, args.ID).Error; err != nil {
		return AccountView{}, fmt.Errorf("账号不存在: %w", err)
	}
	// 账号名即 GitHub 用户名，是仓库归属匹配的依据，创建后禁止修改。
	if name := strings.TrimSpace(args.Name); name != "" && name != acc.Name {
		return AccountView{}, fmt.Errorf("账号名称 %q 不可修改（账号名即 GitHub 用户名，用于仓库归属匹配）", acc.Name)
	}
	if token := strings.TrimSpace(args.Token); token != "" {
		acc.Token = token
	}
	if apiBase := strings.TrimSpace(args.APIBase); apiBase != "" {
		acc.APIBase = apiBase
	}
	acc.Proxy = strings.TrimSpace(args.Proxy)
	acc.ProxyUsername = args.ProxyUsername
	acc.ProxyPassword = args.ProxyPassword
	if acc.Proxy != "" {
		if _, err := ParseProxy(acc.Proxy, acc.ProxyUsername, acc.ProxyPassword); err != nil {
			return AccountView{}, err
		}
	}
	if err := s.db.Save(&acc).Error; err != nil {
		return AccountView{}, err
	}
	s.invalidateClient(acc.ID)
	var n int64
	_ = s.db.Model(&Repository{}).Where("account_id = ?", acc.ID).Count(&n).Error
	return accountView(acc, n), nil
}

func (s *Service) DeleteAccount(ctx context.Context, id uint) error {
	if id == 0 {
		return fmt.Errorf("账号 ID 不能为空")
	}
	var acc Account
	if err := scopeDB(s.db, ctx).First(&acc, id).Error; err != nil {
		return fmt.Errorf("账号不存在: %w", err)
	}
	var repos []Repository
	_ = s.db.Where("account_id = ?", id).Find(&repos).Error
	activeID := s.activeRepositoryID(ctx)

	err := s.db.Transaction(func(tx *gorm.DB) error {
		for _, r := range repos {
			if err := tx.Where("repository_id = ?", r.ID).Delete(&Asset{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("account_id = ?", id).Delete(&Repository{}).Error; err != nil {
			return err
		}
		return tx.Delete(&Account{}, id).Error
	})
	if err != nil {
		return err
	}
	s.invalidateClient(id)
	if activeID != 0 {
		for _, r := range repos {
			if r.ID == activeID {
				return s.pickActiveRepository(ctx)
			}
		}
	}
	return nil
}

// ---------- 仓库 CRUD ----------

func (s *Service) cdnBase(ctx context.Context, owner, repo, branch string) string {
	return fmt.Sprintf("%s/gh/%s/%s@%s", s.CDNBaseForContext(ctx), owner, repo, branch)
}

func (s *Service) repositoryView(ctx context.Context, r Repository, acc Account, activeID uint) RepositoryView {
	return RepositoryView{
		ID: r.ID, AccountID: r.AccountID, AccountName: acc.Name,
		Owner: r.Owner, Name: r.Name, FullName: r.Owner + "/" + r.Name,
		Branch: r.Branch, Description: r.Description,
		Private: r.Private, CDNBase: s.cdnBase(ctx, r.Owner, r.Name, r.Branch),
		IsActive: activeID == r.ID, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// activeRepositoryID 返回指定系统账号的当前激活仓库（全局设置按 userID 区分）。
func (s *Service) activeRepositoryID(ctx context.Context) uint {
	key := SettingActiveRepository
	if uid := UserIDFromContext(ctx); uid != 0 {
		key = fmt.Sprintf("%s_%d", SettingActiveRepository, uid)
	}
	id, _ := strconv.ParseUint(getSetting(s.db, key), 10, 64)
	return uint(id)
}

func (s *Service) setActiveRepositoryID(ctx context.Context, id uint) error {
	key := SettingActiveRepository
	if uid := UserIDFromContext(ctx); uid != 0 {
		key = fmt.Sprintf("%s_%d", SettingActiveRepository, uid)
	}
	return setSetting(s.db, key, strconv.FormatUint(uint64(id), 10))
}

func (s *Service) ListRepositories(ctx context.Context) ([]RepositoryView, error) {
	var repos []Repository
	if err := scopeDB(s.db.Order("id asc"), ctx).Find(&repos).Error; err != nil {
		return nil, err
	}
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	accMap := make(map[uint]AccountView, len(accounts))
	for _, a := range accounts {
		accMap[a.ID] = a
	}
	activeID := s.activeRepositoryID(ctx)
	out := make([]RepositoryView, 0, len(repos))
	for _, r := range repos {
		out = append(out, RepositoryView{
			ID: r.ID, AccountID: r.AccountID, AccountName: accMap[r.AccountID].Name,
			Owner: r.Owner, Name: r.Name, FullName: r.Owner + "/" + r.Name,
			Branch: r.Branch, Description: r.Description,
			Private: r.Private, CDNBase: s.cdnBase(ctx, r.Owner, r.Name, r.Branch),
			IsActive: activeID == r.ID, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		})
	}
	return out, nil
}

func (s *Service) ActiveRepository(ctx context.Context) (RepositoryView, error) {
	repos, err := s.ListRepositories(ctx)
	if err != nil {
		return RepositoryView{}, err
	}
	for _, r := range repos {
		if r.IsActive {
			return r, nil
		}
	}
	if len(repos) > 0 {
		return repos[0], nil
	}
	return RepositoryView{}, fmt.Errorf("尚未登记任何 GitHub 仓库")
}

func (s *Service) pickActiveRepository(ctx context.Context) error {
	var first Repository
	if err := scopeDB(s.db.Order("id asc"), ctx).First(&first).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return s.setActiveRepositoryID(ctx, 0)
		}
		return err
	}
	return s.setActiveRepositoryID(ctx, first.ID)
}

func (s *Service) SetActiveRepository(ctx context.Context, id uint) error {
	if id == 0 {
		return fmt.Errorf("仓库 ID 不能为空")
	}
	var r Repository
	if err := scopeDB(s.db, ctx).First(&r, id).Error; err != nil {
		return fmt.Errorf("仓库不存在: %w", err)
	}
	return s.setActiveRepositoryID(ctx, id)
}

// detectDefaultBranch 从 GitHub 读取仓库默认分支；失败时给出明确提示，避免误用 main。
func (s *Service) detectDefaultBranch(ctx context.Context, acc Account, owner, name string) (string, error) {
	info, err := s.clientFor(acc, s.CDNBaseForContext(ctx)).GetRepo(ctx, RepoRef{Owner: owner, Repo: name})
	if err != nil {
		return "", fmt.Errorf("读取 %s/%s 默认分支失败（可显式指定 branch）: %w", owner, name, err)
	}
	if info.DefaultBranch == "" {
		return "", fmt.Errorf("GitHub 未返回 %s/%s 的默认分支，请显式指定 branch", owner, name)
	}
	return info.DefaultBranch, nil
}

func (s *Service) CreateRepository(ctx context.Context, args CreateRepositoryArgs) (RepositoryView, error) {
	owner, name := strings.TrimSpace(args.Owner), strings.TrimSpace(args.Name)
	urlBranch := ""
	if strings.TrimSpace(args.URL) != "" {
		var err error
		owner, name, urlBranch, err = ParseRepoURL(args.URL)
		if err != nil {
			return RepositoryView{}, err
		}
	}
	if owner == "" || name == "" {
		return RepositoryView{}, fmt.Errorf("请提供仓库 URL（如 https://github.com/owner/repo）或 owner + name")
	}
	if err := validateRepoName(owner); err != nil {
		return RepositoryView{}, fmt.Errorf("Owner 非法: %w", err)
	}
	if err := validateRepoName(name); err != nil {
		return RepositoryView{}, err
	}

	// 归属账号按仓库 Owner（即 GitHub 用户名）自动匹配；账号名约定为 GitHub 用户名。
	// 未匹配到同名账号时，才回退到当前激活账号或第一个账号（兼容组织仓库等场景）。
	accountID := args.AccountID
	if accountID == 0 {
		var matched Account
		if err := scopeDB(s.db.Where("lower(name) = lower(?)", owner), ctx).First(&matched).Error; err == nil {
			accountID = matched.ID
		}
	}
	if accountID == 0 {
		if active, err := s.ActiveRepository(ctx); err == nil {
			accountID = active.AccountID
		}
	}
	if accountID == 0 {
		var first Account
		if err := scopeDB(s.db.Order("id asc"), ctx).First(&first).Error; err != nil {
			return RepositoryView{}, fmt.Errorf("请先添加 GitHub 账号")
		}
		accountID = first.ID
	}
	var acc Account
	if err := scopeDB(s.db, ctx).First(&acc, accountID).Error; err != nil {
		return RepositoryView{}, fmt.Errorf("账号不存在: %w", err)
	}

	// 分支优先级：显式 branch > URL 中的分支 > GitHub 默认分支自动探测。
	branch := strings.TrimSpace(args.Branch)
	if branch == "" || branch == "auto" {
		branch = urlBranch
	}
	if branch == "" || branch == "auto" {
		var err error
		branch, err = s.detectDefaultBranch(ctx, acc, owner, name)
		if err != nil {
			return RepositoryView{}, err
		}
	}

	r := Repository{
		UserID:    UserIDFromContext(ctx),
		AccountID: acc.ID, Owner: owner, Name: name, Branch: branch, Prefix: "",
		Description: strings.TrimSpace(args.Description), Private: args.Private,
	}
	if err := s.db.Create(&r).Error; err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return RepositoryView{}, fmt.Errorf("该账号下已登记 %s/%s", owner, name)
		}
		return RepositoryView{}, err
	}
	var count int64
	_ = scopeDB(s.db.Model(&Repository{}), ctx).Count(&count)
	if args.Activate || count == 1 || s.activeRepositoryID(ctx) == 0 {
		_ = s.SetActiveRepository(ctx, r.ID)
	}
	return s.repositoryView(ctx, r, acc, s.activeRepositoryID(ctx)), nil
}

func (s *Service) UpdateRepository(ctx context.Context, args UpdateRepositoryArgs) (RepositoryView, error) {
	if args.ID == 0 {
		return RepositoryView{}, fmt.Errorf("仓库 ID 不能为空")
	}
	var r Repository
	if err := scopeDB(s.db, ctx).First(&r, args.ID).Error; err != nil {
		return RepositoryView{}, fmt.Errorf("仓库不存在: %w", err)
	}
	if strings.TrimSpace(args.URL) != "" {
		owner, name, branch, err := ParseRepoURL(args.URL)
		if err != nil {
			return RepositoryView{}, err
		}
		r.Owner, r.Name = owner, name
		if strings.TrimSpace(args.Branch) == "" && branch != "" {
			r.Branch = branch
		}
	}
	if owner := strings.TrimSpace(args.Owner); owner != "" {
		if err := validateRepoName(owner); err != nil {
			return RepositoryView{}, err
		}
		r.Owner = owner
	}
	if name := strings.TrimSpace(args.Name); name != "" {
		if err := validateRepoName(name); err != nil {
			return RepositoryView{}, err
		}
		r.Name = name
	}
	branch := strings.TrimSpace(args.Branch)
	if branch == "auto" {
		var acc Account
		if err := scopeDB(s.db, ctx).First(&acc, r.AccountID).Error; err != nil {
			return RepositoryView{}, fmt.Errorf("账号不存在: %w", err)
		}
		var err error
		branch, err = s.detectDefaultBranch(ctx, acc, r.Owner, r.Name)
		if err != nil {
			return RepositoryView{}, err
		}
	}
	if branch != "" {
		r.Branch = branch
	}
	if args.Description != "" {
		r.Description = args.Description
	}
	if args.AccountID != 0 {
		var acc Account
		if err := scopeDB(s.db, ctx).First(&acc, args.AccountID).Error; err != nil {
			return RepositoryView{}, fmt.Errorf("账号不存在: %w", err)
		}
		r.AccountID = args.AccountID
	}
	if err := s.db.Save(&r).Error; err != nil {
		return RepositoryView{}, err
	}
	var acc Account
	_ = s.db.First(&acc, r.AccountID).Error
	return s.repositoryView(ctx, r, acc, s.activeRepositoryID(ctx)), nil
}

func (s *Service) DeleteRepository(ctx context.Context, id uint) error {
	if id == 0 {
		return fmt.Errorf("仓库 ID 不能为空")
	}
	var r Repository
	if err := scopeDB(s.db, ctx).First(&r, id).Error; err != nil {
		return fmt.Errorf("仓库不存在: %w", err)
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("repository_id = ?", id).Delete(&Asset{}).Error; err != nil {
			return err
		}
		return tx.Delete(&Repository{}, id).Error
	})
	if err != nil {
		return err
	}
	if s.activeRepositoryID(ctx) == id {
		return s.pickActiveRepository(ctx)
	}
	return nil
}

// ---------- 目标解析（支持按 ID、owner/repo 或当前激活仓库） ----------

type targetSelector struct {
	AccountID    uint
	RepositoryID uint
	Owner        string
	Repo         string
	Branch       string
	Proxy        string
}

type resolvedTarget struct {
	Account    Account
	Repository Repository
	Client     *GitHubClient
	Ref        RepoRef
}

// DefaultBranch 返回仓库在 GitHub 上的当前默认分支；与本地登记分支不一致时自动纠正，
// 避免远端修改默认分支后继续沿用旧分支导致 404。结果短时缓存，远端不可达时回退到本地登记值。
func (s *Service) DefaultBranch(ctx context.Context, repositoryID uint, proxy string) string {
	if repositoryID == 0 {
		return ""
	}
	now := time.Now()
	s.mu.RLock()
	entry, ok := s.branchCache[repositoryID]
	s.mu.RUnlock()
	if ok && now.Sub(entry.at) < 60*time.Second {
		return entry.branch
	}
	var r Repository
	if err := scopeDB(s.db, ctx).First(&r, repositoryID).Error; err != nil {
		return ""
	}
	var acc Account
	if err := scopeDB(s.db, ctx).First(&acc, r.AccountID).Error; err != nil {
		return r.Branch
	}
	info, err := s.clientFor(acc, s.CDNBaseForContext(ctx)).GetRepo(ctx, RepoRef{
		Owner: r.Owner, Repo: r.Name, Proxy: proxy,
	})
	if err != nil || info.DefaultBranch == "" {
		return r.Branch
	}
	if info.DefaultBranch != r.Branch {
		_ = scopeDB(s.db, ctx).Model(&Repository{}).Where("id = ?", r.ID).Update("branch", info.DefaultBranch).Error
	}
	s.mu.Lock()
	s.branchCache[repositoryID] = branchCacheEntry{branch: info.DefaultBranch, at: now}
	s.mu.Unlock()
	return info.DefaultBranch
}

// RefreshDefaultBranch 忽略短时缓存，重新向 GitHub 确认默认分支并纠正本地记录。
func (s *Service) RefreshDefaultBranch(ctx context.Context, repositoryID uint, proxy string) string {
	s.mu.Lock()
	delete(s.branchCache, repositoryID)
	s.mu.Unlock()
	return s.DefaultBranch(ctx, repositoryID, proxy)
}

func (s *Service) resolveTarget(ctx context.Context, sel targetSelector) (resolvedTarget, error) {
	var r Repository
	switch {
	case sel.RepositoryID != 0:
		if err := scopeDB(s.db, ctx).First(&r, sel.RepositoryID).Error; err != nil {
			return resolvedTarget{}, fmt.Errorf("仓库 ID %d 不存在", sel.RepositoryID)
		}
	case sel.Owner != "" && sel.Repo != "":
		q := scopeDB(s.db.Where("owner = ? AND name = ?", sel.Owner, sel.Repo), ctx)
		if sel.AccountID != 0 {
			q = q.Where("account_id = ?", sel.AccountID)
		}
		var matches []Repository
		if err := q.Find(&matches).Error; err != nil {
			return resolvedTarget{}, err
		}
		if len(matches) == 0 {
			return resolvedTarget{}, fmt.Errorf("未登记仓库 %s/%s，请先在「账号与仓库」中添加", sel.Owner, sel.Repo)
		}
		activeID := s.activeRepositoryID(ctx)
		r = matches[0]
		for _, m := range matches {
			if m.ID == activeID {
				r = m
				break
			}
		}
	case sel.AccountID != 0:
		if err := scopeDB(s.db.Where("account_id = ?", sel.AccountID).Order("id asc"), ctx).First(&r).Error; err != nil {
			return resolvedTarget{}, fmt.Errorf("该账号下尚未登记仓库，请先添加仓库")
		}
	default:
		activeID := s.activeRepositoryID(ctx)
		if activeID != 0 {
			if err := scopeDB(s.db, ctx).First(&r, activeID).Error; err == nil {
				break
			}
		}
		if err := scopeDB(s.db.Order("id asc"), ctx).First(&r).Error; err != nil {
			return resolvedTarget{}, fmt.Errorf("尚未添加 GitHub 账号与仓库，请在 Web 界面左侧「账号与仓库」添加")
		}
	}

	var acc Account
	if err := scopeDB(s.db, ctx).First(&acc, r.AccountID).Error; err != nil {
		return resolvedTarget{}, fmt.Errorf("仓库关联的账号不存在: %w", err)
	}
	branch := sel.Branch
	if branch == "" {
		branch = s.DefaultBranch(ctx, r.ID, sel.Proxy)
		if branch == "" {
			branch = r.Branch
		}
	}
	return resolvedTarget{
		Account:    acc,
		Repository: r,
		Client:     s.clientFor(acc, s.CDNBaseForContext(ctx)),
		Ref:        RepoRef{Owner: r.Owner, Repo: r.Name, Branch: branch, Proxy: sel.Proxy},
	}, nil
}

func (s *Service) resolveAccount(ctx context.Context, sel targetSelector) (Account, *GitHubClient, error) {
	t, err := s.resolveTarget(ctx, sel)
	if err != nil {
		return Account{}, nil, err
	}
	return t.Account, t.Client, nil
}

// ---------- GitHub 远程操作 ----------

// recordActivity 写入单条系统账号的上传/转换历史（记录失败不影响主流程）。
func (s *Service) recordActivity(uid uint, a Activity) {
	a.UserID = uid
	_ = s.db.Create(&a).Error
}

// RecordActivity 供 Web 层记录上传前校验失败等未进入 Service.UploadImage 的尝试。
func (s *Service) RecordActivity(ctx context.Context, a Activity) {
	s.recordActivity(UserIDFromContext(ctx), a)
}

// upsertAsset 按 (repository_id, path) 更新本地资产索引。
// 同名覆盖时必须更新 blob_sha/commit_sha/url；去重命中（无新提交）则保留已有固定链接。
func (s *Service) upsertAsset(a Asset) {
	cols := []clause.Column{{Name: "repository_id"}, {Name: "path"}}
	updates := map[string]interface{}{
		"user_id":   a.UserID,
		"sha256":    a.SHA256,
		"blob_sha":  a.BlobSHA,
		"mime_type": a.MimeType,
		"size":      a.Size,
		"strategy":  a.Strategy,
	}
	if a.CommitSHA != "" {
		updates["commit_sha"] = a.CommitSHA
		updates["immutable_url"] = a.ImmutableURL
		updates["url"] = a.URL
	}
	_ = s.db.Clauses(clause.OnConflict{Columns: cols, DoUpdates: clause.Assignments(updates)}).Create(&a).Error
}

// FreshCDNURLs 为本地资产索引与远端 blob SHA 一致的文件返回 commit 固定 CDN 链接。
// jsDelivr 分支 URL 会缓存旧内容且忽略查询参数，使用 commit 固定版本可避免同名覆盖后看到旧图。
func (s *Service) FreshCDNURLs(ctx context.Context, repositoryID uint, files []FileInfo) map[string]string {
	out := make(map[string]string)
	if repositoryID == 0 || len(files) == 0 {
		return out
	}
	blobByPath := make(map[string]string, len(files))
	for _, f := range files {
		if f.Type == "file" && f.Path != "" && f.SHA != "" {
			blobByPath[f.Path] = f.SHA
		}
	}
	if len(blobByPath) == 0 {
		return out
	}
	var assets []Asset
	if err := scopeDB(s.db.Where("repository_id = ?", repositoryID), ctx).Find(&assets).Error; err != nil {
		return out
	}
	for _, a := range assets {
		if a.CommitSHA == "" || a.ImmutableURL == "" || a.BlobSHA == "" {
			continue
		}
		if blobByPath[a.Path] == a.BlobSHA {
			out[a.Path] = a.ImmutableURL
		}
	}
	return out
}

type ClientTransformUpload struct {
	ThumbData []byte // 浏览器生成的 WebP 缩略图，可为空
}

// UploadImage 校验并上传一个文件，写入本地资产索引与用户上传/转换记录，返回 jsDelivr 链接。
// MCP 与 Web 默认均走服务端格式转换与缩略图生成。
func (s *Service) UploadImage(ctx context.Context, args UploadImageArgs) (UploadResult, error) {
	return s.uploadImage(ctx, args, nil)
}

// UploadImageWithClientTransform 用于开启「前端格式处理」后的 Web 上传：
// 主文件已由浏览器按账号配置转换，client 携带可选的 WebP 缩略图。
// 服务端跳过图片解码/缩放/编码，仅做校验、内容寻址与仓库上传。
func (s *Service) UploadImageWithClientTransform(ctx context.Context, args UploadImageArgs, client *ClientTransformUpload) (UploadResult, error) {
	return s.uploadImage(ctx, args, client)
}

func (s *Service) uploadImage(ctx context.Context, args UploadImageArgs, client *ClientTransformUpload) (UploadResult, error) {
	uid := UserIDFromContext(ctx)
	rec := Activity{Kind: "upload", Filename: args.Filename, Path: args.Path, Status: "failed"}
	t, err := s.resolveTarget(ctx, targetSelector{
		AccountID: args.AccountID, RepositoryID: args.RepositoryID,
		Owner: args.Owner, Repo: args.Repo, Branch: args.Branch, Proxy: args.Proxy,
	})
	if err != nil {
		rec.Detail = err.Error()
		s.recordActivity(uid, rec)
		return UploadResult{}, err
	}
	rec.Repository = t.Repository.Owner + "/" + t.Repository.Name
	img, err := DecodeFile(args.ImageBase64, args.Filename, s.MaxBytes())
	if err != nil {
		err = fmt.Errorf("文件校验失败: %w", err)
		rec.Detail = err.Error()
		s.recordActivity(uid, rec)
		return UploadResult{}, err
	}
	rec.Size = int64(len(img.Data))
	rec.MimeType = img.Mime
	rec.SourceFormat = strings.ToUpper(strings.TrimPrefix(img.Ext, "."))
	tcfg := s.TransformConfigForContext(ctx)
	var transformed TransformResult
	if client != nil {
		// 前端已按 tcfg 完成转换与缩略图，后台不再解码/编码，也不再调用 ffmpeg
		transformed = TransformResult{
			Data: img.Data, Ext: img.Ext, Mime: img.Mime,
			ThumbData: client.ThumbData,
		}
	} else {
		transformed, err = s.runTransform(ctx, func() (TransformResult, error) {
			return ApplyTransform(img.Data, img.Ext, tcfg)
		})
	}
	if err != nil {
		rec.Detail = err.Error()
		s.recordActivity(uid, rec)
		s.recordActivity(uid, Activity{
			Kind: "convert", Filename: args.Filename, Repository: rec.Repository, Path: args.Path,
			Size: rec.Size, MimeType: rec.MimeType, SourceFormat: rec.SourceFormat,
			ConvertFormat: tcfg.ConvertFormat, ThumbEnabled: tcfg.ThumbEnabled,
			ThumbSize: tcfg.ThumbMaxWidth, ThumbFit: tcfg.ThumbFit,
			Status: "failed", Detail: err.Error(),
		})
		return UploadResult{}, err
	}
	converted := transformed.Ext != img.Ext
	img.Data, img.Ext = transformed.Data, transformed.Ext
	img.Mime = transformed.Mime
	sum := sha256.Sum256(img.Data)
	img.SHA256 = hex.EncodeToString(sum[:])
	img.BlobSHA = gitBlobSHA(img.Data)
	// 图片直接落在仓库根目录；仅当调用方显式指定 path 时才使用子目录。
	res, err := t.Client.Upload(ctx, t.Ref, img, args.Path)
	if err != nil {
		rec.Detail = err.Error()
		s.recordActivity(uid, rec)
		return UploadResult{}, err
	}
	s.upsertAsset(Asset{
		UserID:       uid,
		RepositoryID: t.Repository.ID, Path: res.Path, SHA256: res.SHA256,
		BlobSHA: img.BlobSHA, MimeType: res.MimeType, Size: res.Size,
		CommitSHA: res.Commit, Strategy: res.Strategy,
		URL: res.URL, ImmutableURL: res.ImmutableURL,
	})

	rec.Path = res.Path
	rec.Size = res.Size
	rec.MimeType = res.MimeType
	rec.ConvertFormat = transformed.Ext
	rec.ThumbEnabled = tcfg.ThumbEnabled
	rec.ThumbSize = tcfg.ThumbMaxWidth
	rec.ThumbFit = tcfg.ThumbFit
	rec.Status = "success"
	rec.URL = res.URL

	if converted {
		s.recordActivity(uid, Activity{
			Kind: "convert", Filename: args.Filename, Repository: rec.Repository, Path: res.Path,
			Size: res.Size, MimeType: res.MimeType, SourceFormat: rec.SourceFormat,
			ConvertFormat: strings.ToUpper(strings.TrimPrefix(transformed.Ext, ".")),
			Status:        "success", URL: res.URL,
		})
	}

	if len(transformed.ThumbData) > 0 {
		base := strings.TrimSuffix(path.Base(res.Path), path.Ext(res.Path))
		thumbImg := DecodedImage{
			Data: transformed.ThumbData, Ext: "webp", Mime: "image/webp",
			Name: base + "_thumb.webp",
		}
		sum := sha256.Sum256(thumbImg.Data)
		thumbImg.SHA256 = hex.EncodeToString(sum[:])
		thumbImg.BlobSHA = gitBlobSHA(thumbImg.Data)
		if thumbRes, terr := t.Client.Upload(ctx, t.Ref, thumbImg, args.Path); terr == nil {
			res.ThumbnailURL = thumbRes.URL
			res.ThumbnailPath = thumbRes.Path
			s.upsertAsset(Asset{
				UserID:       uid,
				RepositoryID: t.Repository.ID, Path: thumbRes.Path, SHA256: thumbRes.SHA256,
				BlobSHA: thumbImg.BlobSHA, MimeType: thumbRes.MimeType, Size: thumbRes.Size,
				CommitSHA: thumbRes.Commit, Strategy: thumbRes.Strategy,
				URL: thumbRes.URL, ImmutableURL: thumbRes.ImmutableURL,
			})
			s.recordActivity(uid, Activity{
				Kind: "convert", Filename: args.Filename, Repository: rec.Repository, Path: thumbRes.Path,
				Size: thumbRes.Size, MimeType: thumbRes.MimeType, SourceFormat: rec.SourceFormat,
				ConvertFormat: "WEBP", ThumbEnabled: true,
				ThumbSize: tcfg.ThumbMaxWidth, ThumbFit: tcfg.ThumbFit,
				Status: "success", URL: thumbRes.URL,
			})
		} else {
			s.recordActivity(uid, Activity{
				Kind: "convert", Filename: args.Filename, Repository: rec.Repository, Path: rec.Path,
				Size: rec.Size, MimeType: "image/webp", SourceFormat: rec.SourceFormat,
				ConvertFormat: "WEBP", ThumbEnabled: true,
				ThumbSize: tcfg.ThumbMaxWidth, ThumbFit: tcfg.ThumbFit,
				Status: "failed", Detail: "缩略图上传失败: " + terr.Error(),
			})
		}
	} else if transformed.ThumbErr != nil {
		s.recordActivity(uid, Activity{
			Kind: "convert", Filename: args.Filename, Repository: rec.Repository, Path: rec.Path,
			Size: rec.Size, MimeType: rec.MimeType, SourceFormat: rec.SourceFormat,
			ConvertFormat: "WEBP", ThumbEnabled: true,
			ThumbSize: tcfg.ThumbMaxWidth, ThumbFit: tcfg.ThumbFit,
			Status: "failed", Detail: transformed.ThumbErr.Error(),
		})
	}
	rec.ThumbnailURL = res.ThumbnailURL
	s.recordActivity(uid, rec)
	return res, nil
}

// ListActivities 查询当前系统账号的上传或转换记录（分页）。
// ActivityFilter 描述历史记录查询条件。
type ActivityFilter struct {
	Kind     string // all / upload / convert
	Status   string // all / success / failed
	Keyword  string
	Page     int
	PageSize int
}

func (s *Service) ListActivities(ctx context.Context, kind string, page, pageSize int) ([]Activity, int64, error) {
	return s.ListActivitiesFiltered(ctx, ActivityFilter{Kind: kind, Page: page, PageSize: pageSize})
}

func (s *Service) ListActivitiesFiltered(ctx context.Context, f ActivityFilter) ([]Activity, int64, error) {
	if f.Kind != "all" && f.Kind != "upload" && f.Kind != "convert" {
		f.Kind = "all"
	}
	if f.Status != "success" && f.Status != "failed" {
		f.Status = "all"
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 100 {
		f.PageSize = 20
	}
	q := scopeDB(s.db.Model(&Activity{}), ctx)
	if f.Kind != "all" {
		q = q.Where("kind = ?", f.Kind)
	}
	if f.Status != "all" {
		q = q.Where("status = ?", f.Status)
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := "%" + strings.ReplaceAll(strings.ReplaceAll(kw, "\\", "\\\\"), "%", "\\%") + "%"
		q = q.Where("(filename LIKE ? ESCAPE '\\' OR repository LIKE ? ESCAPE '\\' OR path LIKE ? ESCAPE '\\' OR detail LIKE ? ESCAPE '\\')", like, like, like, like)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []Activity
	err := q.Order("id desc").Offset((f.Page - 1) * f.PageSize).Limit(f.PageSize).Find(&out).Error
	return out, total, err
}

// ListRepos 列出指定 GitHub 账号可访问的远程仓库。
func (s *Service) ListRepos(ctx context.Context, args ListReposArgs) ([]RepoInfo, error) {
	_, gh, err := s.resolveAccount(ctx, targetSelector{
		AccountID: args.AccountID, RepositoryID: args.RepositoryID,
	})
	if err != nil {
		return nil, err
	}
	return gh.ListRepos(ctx, args.Proxy, args.Visibility, args.Sort, args.PerPage, args.Page)
}

// CreateRepo 在 GitHub 创建新仓库，默认同时登记到本地仓库列表。
func (s *Service) CreateRepo(ctx context.Context, args CreateRepoArgs) (CreateRepoResult, error) {
	acc, gh, err := s.resolveAccount(ctx, targetSelector{AccountID: args.AccountID})
	if err != nil {
		return CreateRepoResult{}, err
	}
	res, err := gh.CreateRepo(ctx, args.Proxy, args.Owner, args.Name, args.Description, args.Private, args.AutoInit)
	if err != nil {
		return CreateRepoResult{}, err
	}
	// 创建成功后自动登记到本地多仓库列表（已存在则忽略）。
	idx := strings.IndexByte(res.FullName, '/')
	owner, name := acc.Name, res.FullName
	if idx > 0 {
		owner, name = res.FullName[:idx], res.FullName[idx+1:]
	}
	registered, err := s.CreateRepository(ctx, CreateRepositoryArgs{
		AccountID: acc.ID, Owner: owner, Name: name,
		Branch: res.DefaultBranch, Description: res.Description, Private: res.Private,
	})
	if err != nil && !strings.Contains(err.Error(), "已登记") {
		return CreateRepoResult{}, fmt.Errorf("仓库已创建但登记到本地失败: %w", err)
	}
	res.RepositoryID = registered.ID
	return res, nil
}

func (s *Service) GetRepo(ctx context.Context, args GetRepoArgs) (RepoInfo, error) {
	t, err := s.resolveTarget(ctx, targetSelector{
		AccountID: args.AccountID, RepositoryID: args.RepositoryID,
		Owner: args.Owner, Repo: args.Repo, Proxy: args.Proxy,
	})
	if err != nil {
		return RepoInfo{}, err
	}
	return t.Client.GetRepo(ctx, t.Ref)
}

// ListBranches 列出指定仓库的分支，供 Web 文件浏览器切换分支使用。
func (s *Service) ListBranches(ctx context.Context, args ListBranchesArgs) ([]BranchInfo, error) {
	t, err := s.resolveTarget(ctx, targetSelector{
		AccountID: args.AccountID, RepositoryID: args.RepositoryID,
		Owner: args.Owner, Repo: args.Repo, Proxy: args.Proxy,
	})
	if err != nil {
		return nil, err
	}
	return t.Client.ListBranches(ctx, t.Ref)
}

func (s *Service) ListFiles(ctx context.Context, args ListFilesArgs) ([]FileInfo, error) {
	t, err := s.resolveTarget(ctx, targetSelector{
		AccountID: args.AccountID, RepositoryID: args.RepositoryID,
		Owner: args.Owner, Repo: args.Repo, Branch: args.Ref, Proxy: args.Proxy,
	})
	if err != nil {
		return nil, err
	}
	return t.Client.ListFiles(ctx, t.Ref, args.Path)
}

// CreateDirectory 在当前或指定仓库创建目录（写入 .gitkeep 占位文件）。
func (s *Service) CreateDirectory(ctx context.Context, args CreateDirectoryArgs) (CreateDirectoryResult, error) {
	t, err := s.resolveTarget(ctx, targetSelector{
		AccountID: args.AccountID, RepositoryID: args.RepositoryID,
		Owner: args.Owner, Repo: args.Repo, Branch: args.Ref, Proxy: args.Proxy,
	})
	if err != nil {
		return CreateDirectoryResult{}, err
	}
	return t.Client.CreateDirectory(ctx, t.Ref, args.Path)
}

func (s *Service) DeleteFile(ctx context.Context, args DeleteFileArgs) (DeleteResult, error) {
	t, err := s.resolveTarget(ctx, targetSelector{
		AccountID: args.AccountID, RepositoryID: args.RepositoryID,
		Owner: args.Owner, Repo: args.Repo, Branch: args.Ref, Proxy: args.Proxy,
	})
	if err != nil {
		return DeleteResult{}, err
	}
	res, err := t.Client.DeleteFile(ctx, t.Ref, args.Path, args.Message)
	if err != nil {
		return DeleteResult{}, err
	}
	_ = s.db.Where("repository_id = ? AND path = ?", t.Repository.ID, strings.Trim(args.Path, "/")).Delete(&Asset{}).Error
	return res, nil
}

// DeleteDirectory 删除目录及其全部子文件，并清理对应的本地资产索引。
func (s *Service) DeleteDirectory(ctx context.Context, args DeleteDirectoryArgs) (DeleteResult, error) {
	t, err := s.resolveTarget(ctx, targetSelector{
		AccountID: args.AccountID, RepositoryID: args.RepositoryID,
		Owner: args.Owner, Repo: args.Repo, Branch: args.Ref, Proxy: args.Proxy,
	})
	if err != nil {
		return DeleteResult{}, err
	}
	res, err := t.Client.DeleteDirectory(ctx, t.Ref, args.Path, args.Message)
	if err != nil {
		return DeleteResult{}, err
	}
	dir := strings.Trim(args.Path, "/")
	var assets []Asset
	if err := s.db.Where("repository_id = ?", t.Repository.ID).Find(&assets).Error; err == nil {
		for _, a := range assets {
			if a.Path == dir || strings.HasPrefix(a.Path, dir+"/") {
				_ = s.db.Delete(&Asset{}, a.ID).Error
			}
		}
	}
	return res, nil
}

// GetImageURL 根据 sha256 或仓库路径本地拼出 jsDelivr 链接，不发起网络请求。
func (s *Service) GetImageURL(ctx context.Context, args GetImageURLArgs) (ImageURLResult, error) {
	t, err := s.resolveTarget(ctx, targetSelector{
		AccountID: args.AccountID, RepositoryID: args.RepositoryID,
		Owner: args.Owner, Repo: args.Repo, Branch: args.Ref,
	})
	if err != nil {
		return ImageURLResult{}, err
	}
	path := strings.Trim(args.Path, "/")
	if args.SHA256 != "" {
		if args.Path != "" {
			return ImageURLResult{}, fmt.Errorf("sha256 与 path 只能提供其中一个")
		}
		h := strings.ToLower(strings.TrimSpace(args.SHA256))
		if len(h) != 64 {
			return ImageURLResult{}, fmt.Errorf("sha256 必须是 64 位十六进制字符串")
		}
		if _, err := hex.DecodeString(h); err != nil {
			return ImageURLResult{}, fmt.Errorf("sha256 不是合法十六进制: %w", err)
		}
		ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(args.Ext)), ".")
		if ext == "" {
			ext = "png"
		}
		path, err = BuildObjectPath("", h, ext)
		if err != nil {
			return ImageURLResult{}, err
		}
	}
	if path == "" {
		return ImageURLResult{}, fmt.Errorf("必须提供 sha256 或 path")
	}
	if _, err := SanitizePrefix(path); err != nil {
		return ImageURLResult{}, fmt.Errorf("文件路径非法: %w", err)
	}
	ref := t.Ref
	return ImageURLResult{
		URL:    t.Client.jsDelivrURL(ref, ref.Branch, path),
		Path:   path,
		Owner:  ref.Owner,
		Repo:   ref.Repo,
		Branch: ref.Branch,
	}, nil
}

// ListAssets 查询本地上传索引。
func (s *Service) ListAssets(ctx context.Context, args ListAssetsArgs) ([]Asset, error) {
	if args.Limit <= 0 || args.Limit > 500 {
		args.Limit = 100
	}
	q := scopeDB(s.db.Model(&Asset{}), ctx)
	if args.RepositoryID != 0 {
		q = q.Where("repository_id = ?", args.RepositoryID)
	} else if args.AccountID != 0 {
		var ids []uint
		_ = scopeDB(s.db.Model(&Repository{}).Where("account_id = ?", args.AccountID), ctx).Pluck("id", &ids).Error
		q = q.Where("repository_id IN ?", ids)
	} else if active := s.activeRepositoryID(ctx); active != 0 {
		q = q.Where("repository_id = ?", active)
	}
	if h := strings.TrimSpace(args.SHA256); h != "" {
		q = q.Where("sha256 = ?", strings.ToLower(h))
	}
	var out []Asset
	err := q.Order("id desc").Limit(args.Limit).Find(&out).Error
	return out, err
}
