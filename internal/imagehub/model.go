package imagehub

import "time"

// 所有业务表统一使用 imghub_ 前缀，避免与同库其它应用冲突。
const (
	TableAccount    = "imghub_account"
	TableRepository = "imghub_repository"
	TableAsset      = "imghub_asset"
	TableSetting    = "imghub_setting"
	TableUser       = "imghub_user"
	TableActivity   = "imghub_activity"
	TableEmailCode  = "imghub_email_code"
	TableWebEvent   = "imghub_web_event"
)

// User 是系统登录账号。每个系统账号拥有独立的 GitHub 账号/仓库、预览模式与 CDN 镜像设置。
type User struct {
	ID             uint      `gorm:"primaryKey" json:"id"`
	Username       string    `gorm:"size:255;not null;uniqueIndex" json:"username"`
	Email          string    `gorm:"size:255;index" json:"email"`
	PasswordHash   string    `gorm:"size:255;not null" json:"-"`
	MCPToken       string    `gorm:"size:255;not null;uniqueIndex" json:"mcp_token"`
	ViewMode       string    `gorm:"size:16;not null;default:grid" json:"view_mode"`
	CDNBase        string    `gorm:"size:512" json:"cdn_base"`
	ConvertFormat  string    `gorm:"size:16;not null;default:''" json:"convert_format"` // "", "webp", "jpg"
	ThumbEnabled   bool      `gorm:"not null;default:false" json:"thumb_enabled"`
	ThumbMaxWidth  int       `gorm:"not null;default:640" json:"thumb_max_width"`
	ThumbMaxHeight int       `gorm:"not null;default:640" json:"thumb_max_height"`
	ThumbFit       string    `gorm:"size:16;not null;default:'contain'" json:"thumb_fit"` // contain / cover / fill
	IsAdmin        bool      `gorm:"not null;default:false" json:"is_admin"`
	Disabled       bool      `gorm:"not null;default:false" json:"disabled"`
	// MustSetPassword 标记通过邮箱验证码首次开通、尚未自行设置密码的账号。
	MustSetPassword bool      `gorm:"not null;default:false" json:"-"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (User) TableName() string { return TableUser }

// UserView 是对外暴露的系统账号视图（不含密码哈希）。
type UserView struct {
	ID        uint      `json:"id"`
	Username  string    `json:"username"`
	Email     string    `json:"email"`
	MCPToken  string    `json:"mcp_token"`
	ViewMode  string    `json:"view_mode"`
	CDNBase   string    `json:"cdn_base"`
	IsAdmin         bool      `json:"is_admin"`
	Disabled        bool      `json:"disabled"`
	MustSetPassword bool      `json:"must_set_password"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Account 是一个 GitHub 身份（PAT + 可选 API 地址与代理），归属某个系统账号。
// 一个账号可绑定多个仓库；Token 仅持久化在本地 SQLite，不通过 JSON 输出。
type Account struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	UserID        uint      `gorm:"index;not null;default:0;uniqueIndex:idx_imghub_account_user_name" json:"user_id"`
	Name          string    `gorm:"size:80;not null;uniqueIndex:idx_imghub_account_user_name" json:"name"`
	Token         string    `gorm:"type:text;not null" json:"-"`
	APIBase       string    `gorm:"size:255" json:"api_base"`
	Proxy         string    `gorm:"size:512" json:"proxy"`
	ProxyUsername string    `gorm:"size:255" json:"-"`
	ProxyPassword string    `gorm:"size:255" json:"-"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`

	Repositories []Repository `gorm:"foreignKey:AccountID;constraint:OnDelete:CASCADE" json:"-"`
}

func (Account) TableName() string { return TableAccount }

// AccountView 是对外暴露的账号视图（脱敏 Token）。
type AccountView struct {
	ID              uint      `json:"id"`
	Name            string    `json:"name"`
	HasToken        bool      `json:"has_token"`
	APIBase         string    `json:"api_base"`
	Proxy           string    `json:"proxy"`
	ProxySummary    string    `json:"proxy_summary"`
	RepositoryCount int64     `json:"repository_count"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Repository 是绑定到某个 GitHub 账号的图床仓库，归属某个系统账号。
type Repository struct {
	ID        uint   `gorm:"primaryKey" json:"id"`
	UserID    uint   `gorm:"index;not null;default:0" json:"user_id"`
	AccountID uint   `gorm:"index;not null;uniqueIndex:idx_imghub_repo_account_owner_name" json:"account_id"`
	Owner     string `gorm:"size:100;not null;uniqueIndex:idx_imghub_repo_account_owner_name" json:"owner"`
	Name      string `gorm:"size:100;not null;uniqueIndex:idx_imghub_repo_account_owner_name" json:"name"`
	Branch    string `gorm:"size:100;not null;default:main" json:"branch"`
	// Prefix 仅为兼容旧数据库列保留；新登记仓库一律写入空串，图片直接落在仓库根目录。
	Prefix      string    `gorm:"size:255;not null" json:"-"`
	Description string    `gorm:"size:500" json:"description,omitempty"`
	Private     bool      `json:"private"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`

	Account Account `gorm:"foreignKey:AccountID;constraint:OnDelete:CASCADE" json:"-"`
}

func (Repository) TableName() string { return TableRepository }

// RepositoryView 附带账号名与 CDN 基址，供 Web 与 MCP 使用。
type RepositoryView struct {
	ID          uint      `json:"id"`
	AccountID   uint      `json:"account_id"`
	AccountName string    `json:"account_name"`
	Owner       string    `json:"owner"`
	Name        string    `json:"name"`
	FullName    string    `json:"full_name"`
	Branch      string    `json:"branch"`
	Description string    `json:"description,omitempty"`
	Private     bool      `json:"private"`
	CDNBase     string    `json:"cdn_base"`
	IsActive    bool      `json:"is_active"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Asset 是本地上传索引：记录每次写入或去重的图片及其 CDN 链接。
// 与 GitHub 远端内容互为索引，便于 Web 快速检索、统计与生成历史链接。
type Asset struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	UserID       uint      `gorm:"index;not null;default:0" json:"user_id"`
	RepositoryID uint      `gorm:"index;not null;uniqueIndex:idx_imghub_asset_repo_path" json:"repository_id"`
	Path         string    `gorm:"size:1024;not null;uniqueIndex:idx_imghub_asset_repo_path" json:"path"`
	SHA256       string    `gorm:"size:64;index" json:"sha256"`
	BlobSHA      string    `gorm:"size:40" json:"blob_sha"`
	MimeType     string    `gorm:"size:100" json:"mime_type"`
	Size         int64     `json:"size"`
	CommitSHA    string    `gorm:"size:40" json:"commit_sha,omitempty"`
	Strategy     string    `gorm:"size:20" json:"strategy"`
	URL          string    `gorm:"type:text" json:"url"`
	ImmutableURL string    `gorm:"type:text" json:"immutable_url,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (Asset) TableName() string { return TableAsset }

// Activity 记录单个系统账号的上传与转换历史，按账号严格隔离。
type Activity struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	UserID        uint      `gorm:"index;not null;default:0" json:"user_id"`
	Kind          string    `gorm:"size:16;index;not null" json:"kind"` // upload / convert
	Filename      string    `gorm:"size:255" json:"filename"`
	Repository    string    `gorm:"size:255" json:"repository"`
	Path          string    `gorm:"size:1024" json:"path"`
	Size          int64     `json:"size"`
	MimeType      string    `gorm:"size:100" json:"mime_type"`
	SourceFormat  string    `gorm:"size:16" json:"source_format"`
	ConvertFormat string    `gorm:"size:16" json:"convert_format"`
	ThumbEnabled  bool      `json:"thumb_enabled"`
	ThumbSize     int       `json:"thumb_size"`
	ThumbFit      string    `gorm:"size:16" json:"thumb_fit"`
	Status        string    `gorm:"size:16;not null" json:"status"` // success / failed
	Detail        string    `gorm:"type:text" json:"detail"`
	URL           string    `gorm:"type:text" json:"url"`
	ThumbnailURL  string    `gorm:"type:text" json:"thumbnail_url"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (Activity) TableName() string { return TableActivity }

// EmailCode 保存邮箱注册/登录验证码（仅存哈希，不存明文）。
type EmailCode struct {
	ID        uint       `gorm:"primaryKey" json:"id"`
	Email     string     `gorm:"size:255;index;not null" json:"email"`
	CodeHash  string     `gorm:"size:64;not null" json:"-"`
	Purpose   string     `gorm:"size:16;not null" json:"purpose"` // register / login
	ExpiresAt time.Time  `gorm:"not null" json:"expires_at"`
	UsedAt    *time.Time `json:"used_at"`
	Attempts  int        `gorm:"not null;default:0" json:"attempts"`
	CreatedAt time.Time  `json:"created_at"`
}

func (EmailCode) TableName() string { return TableEmailCode }

// WebEvent 是匿名站点访问与关键转化事件，用于推广效果统计。
// 不记录 IP、邮箱、文件名、令牌或任何请求参数，仅保存匿名访客标识与归因维度。
type WebEvent struct {
	ID        uint      `gorm:"primaryKey"`
	VisitorID string    `gorm:"size:64;index;not null"`
	Name      string    `gorm:"size:48;index;not null"`
	Path      string    `gorm:"size:255;index;not null"`
	Source    string    `gorm:"size:120;index;not null"`
	Medium    string    `gorm:"size:60;not null"`
	Campaign  string    `gorm:"size:120;not null"`
	Lang      string    `gorm:"size:8;not null"`
	Day       string    `gorm:"size:10;index;not null"`
	CreatedAt time.Time `gorm:"index"`
}

func (WebEvent) TableName() string { return TableWebEvent }

// Setting 保存服务级运行时状态（如账号模式、代理开关）。
type Setting struct {
	Key       string `gorm:"primaryKey;size:80"`
	Value     string `gorm:"type:text"`
	UpdatedAt time.Time
}

func (Setting) TableName() string { return TableSetting }

const (
	SettingActiveRepository = "active_repository_id"
	// SettingCDNBase 是未登录（单用户模式）时兼容旧配置的全局 CDN 基址。
	SettingCDNBase = "cdn_base"
	// SettingProxyEnabled 是全局代理总开关（true/false），持久化到 SQLite。
	SettingProxyEnabled = "proxy_enabled"
	// SettingAccountMode 控制是否开启多系统账号模式（开启后 Web 必须登录）。
	SettingAccountMode = "account_mode"
	// SettingConvertConcurrency 控制格式转换与缩略图生成的最大并发任务数。
	SettingConvertConcurrency = "convert_concurrency"
	// SettingClientTransform 控制 Web 上传是否由浏览器完成格式转换与缩略图生成（MCP 仍走服务端）。
	SettingClientTransform = "client_transform"
	// SettingMaxBytes 控制服务级单文件上限（字节），未设置时回退到启动配置 IMG_HUB_MAX_BYTES。
	SettingMaxBytes = "max_bytes"
	// SettingEmailAuthEnabled 控制是否启用邮箱注册与验证码登录。
	SettingEmailAuthEnabled = "email_auth_enabled"
	// SettingEmailRegisterEnabled 控制是否允许通过邮箱验证码注册新系统账号。
	SettingEmailRegisterEnabled = "email_register_enabled"
	// SettingMailAPIURL / SettingMailAPIKey 等为邮件发送服务（oqumail）配置。
	SettingMailAPIURL   = "mail_api_url"
	SettingMailAPIKey   = "mail_api_key"
	SettingMailFrom     = "mail_from"
	SettingMailFromName = "mail_from_name"

	DefaultAdminUsername = "admin"
	DefaultAdminPassword = "imghub.redtea.top"
)
