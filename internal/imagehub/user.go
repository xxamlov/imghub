package imagehub

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

var (
	machineOnce sync.Once
	machineCode string
)

// MachineCode 返回由本机机器标识（主机名 + 网卡 MAC + 系统用户）派生的稳定摘要。
// 用于生成默认管理员的 MCP Token 与登录会话签名密钥，重启后保持不变。
func MachineCode() string {
	machineOnce.Do(func() {
		var b strings.Builder
		if h, err := os.Hostname(); err == nil {
			b.WriteString(h)
		} else {
			b.WriteString("unknown-host")
		}
		if ifaces, err := net.Interfaces(); err == nil {
			for _, iface := range ifaces {
				if iface.Flags&net.FlagLoopback != 0 {
					continue
				}
				mac := iface.HardwareAddr.String()
				if mac != "" {
					b.WriteByte('|')
					b.WriteString(mac)
				}
			}
		}
		if u, err := user.Current(); err == nil {
			b.WriteByte('|')
			b.WriteString(u.Username)
		}
		sum := sha256.Sum256([]byte(b.String()))
		machineCode = hex.EncodeToString(sum[:])
	})
	return machineCode
}

// DefaultMCPToken 由本机机器码生成默认管理员的 MCP Token。
func DefaultMCPToken() string {
	return "imghub_" + MachineCode()[:40]
}

// mcpTokenForUser 基于机器码与用户名派生该用户的 MCP Token（稳定且各用户不同）。
func mcpTokenForUser(username string) string {
	sum := sha256.Sum256([]byte(MachineCode() + "|user|" + username))
	return "imghub_" + hex.EncodeToString(sum[:])[:40]
}

// sessionSecret 用于签名 Web 登录会话 Cookie。
func sessionSecret() string { return MachineCode() }

// UserViewOf 返回脱敏后的系统账号视图（不含密码哈希）。
func UserViewOf(u User) UserView {
	return UserView{
		ID: u.ID, Username: u.Username, Email: u.Email, MCPToken: u.MCPToken,
		ViewMode: u.ViewMode, CDNBase: u.CDNBase, IsAdmin: u.IsAdmin,
		Disabled: u.Disabled, MustSetPassword: u.MustSetPassword,
		CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
	}
}

func userView(u User) UserView { return UserViewOf(u) }

// EnsureAdminUser 保证 imghub_user 中至少存在默认管理员 admin（密码 imghub.redtea.top）。
func EnsureAdminUser(db *gorm.DB) (User, error) {
	var existing []User
	if err := db.Order("id asc").Find(&existing).Error; err != nil {
		return User{}, err
	}
	for _, u := range existing {
		if u.IsAdmin && !u.Disabled {
			return u, nil
		}
	}
	if len(existing) > 0 {
		return existing[0], nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(DefaultAdminPassword), bcrypt.DefaultCost)
	if err != nil {
		return User{}, err
	}
	admin := User{
		Username:     DefaultAdminUsername,
		PasswordHash: string(hash),
		MCPToken:     DefaultMCPToken(),
		ViewMode:     "grid",
		IsAdmin:      true,
	}
	if err := db.Create(&admin).Error; err != nil {
		return User{}, err
	}
	return admin, nil
}

func (s *Service) DefaultAdmin() (User, error) {
	var u User
	err := s.db.Where("is_admin = ?", true).Order("id asc").First(&u).Error
	if err != nil {
		err = s.db.Order("id asc").First(&u).Error
	}
	return u, err
}

func (s *Service) UserByID(id uint) (User, error) {
	var u User
	if id == 0 {
		return User{}, fmt.Errorf("系统账号 ID 不能为空")
	}
	err := s.db.First(&u, id).Error
	return u, err
}

func (s *Service) UserByMCPToken(token string) (User, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return User{}, fmt.Errorf("MCP Token 不能为空")
	}
	var u User
	if err := s.db.Where("mcp_token = ? AND disabled = ?", token, false).First(&u).Error; err != nil {
		return User{}, fmt.Errorf("MCP Token 无效")
	}
	return u, nil
}

func (s *Service) UserByEmail(email string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return User{}, fmt.Errorf("邮箱不能为空")
	}
	var u User
	if err := s.db.Where("lower(email) = ?", email).First(&u).Error; err != nil {
		return User{}, fmt.Errorf("该邮箱尚未注册")
	}
	return u, nil
}

// AuthenticateUser 支持使用系统账号名或已绑定邮箱配合密码登录。
func (s *Service) AuthenticateUser(identifier, password string) (User, error) {
	id := strings.TrimSpace(identifier)
	var u User
	if err := s.db.Where("username = ? OR lower(email) = ?", id, strings.ToLower(id)).First(&u).Error; err != nil {
		return User{}, fmt.Errorf("账号或密码不正确")
	}
	if u.Disabled {
		return User{}, fmt.Errorf("该账号已禁用")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return User{}, fmt.Errorf("账号或密码不正确")
	}
	return u, nil
}

// SetUserPassword 供邮箱首次开通的账号自行设置登录密码，完成后解除待设密码状态。
func (s *Service) SetUserPassword(userID uint, password string) error {
	if len(password) < 6 {
		return fmt.Errorf("密码长度至少 6 位")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.db.Model(&User{}).Where("id = ?", userID).Updates(map[string]interface{}{
		"password_hash":     string(hash),
		"must_set_password": false,
	}).Error
}

// ListUsers 分页返回系统账号，支持按账号名、绑定邮箱或 MCP Token 关键字搜索，默认按 ID 倒序。
func (s *Service) ListUsers(page, pageSize int, keyword string) ([]UserView, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 10
	}
	query := s.db.Model(&User{})
	if kw := strings.ToLower(strings.TrimSpace(keyword)); kw != "" {
		like := "%" + kw + "%"
		query = query.Where("lower(username) LIKE ? OR lower(email) LIKE ? OR lower(mcp_token) LIKE ?", like, like, like)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var users []User
	if err := query.Order("id desc").Limit(pageSize).Offset((page - 1) * pageSize).Find(&users).Error; err != nil {
		return nil, 0, err
	}
	out := make([]UserView, 0, len(users))
	for _, u := range users {
		out = append(out, userView(u))
	}
	return out, total, nil
}

type CreateUserArgs struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Email    string `json:"email"`
	IsAdmin  bool   `json:"is_admin"`
	ViewMode string `json:"view_mode"`
	CDNBase  string `json:"cdn_base"`
}

// validateEmailUnique 校验可选的绑定邮箱，确保格式合法且未被其他账号占用。
func (s *Service) validateEmailUnique(raw string, excludeID uint) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" {
		return "", nil
	}
	if !emailPattern.MatchString(email) || len(email) > 255 {
		return "", fmt.Errorf("邮箱格式不正确")
	}
	q := s.db.Model(&User{}).Where("lower(email) = ?", email)
	if excludeID != 0 {
		q = q.Where("id <> ?", excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return "", err
	}
	if count > 0 {
		return "", fmt.Errorf("该邮箱已绑定其他账号")
	}
	return email, nil
}

func (s *Service) CreateSystemUser(args CreateUserArgs) (UserView, error) {
	name := strings.TrimSpace(args.Username)
	if name == "" {
		return UserView{}, fmt.Errorf("账号名称不能为空")
	}
	if len(args.Password) < 6 {
		return UserView{}, fmt.Errorf("密码长度至少 6 位")
	}
	email, err := s.validateEmailUnique(args.Email, 0)
	if err != nil {
		return UserView{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(args.Password), bcrypt.DefaultCost)
	if err != nil {
		return UserView{}, err
	}
	mode := args.ViewMode
	if mode != "list" && mode != "grid" {
		mode = "grid"
	}
	u := User{
		Username:     name,
		Email:        email,
		PasswordHash: string(hash),
		MCPToken:     mcpTokenForUser(name),
		ViewMode:     mode,
		CDNBase:      strings.TrimSpace(args.CDNBase),
		IsAdmin:      args.IsAdmin,
	}
	if err := s.db.Create(&u).Error; err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return UserView{}, fmt.Errorf("系统账号 %q 已存在", name)
		}
		return UserView{}, err
	}
	return userView(u), nil
}

type UpdateUserArgs struct {
	ID       uint
	Username string
	Email    *string
	IsAdmin  *bool
	Disabled *bool
	ViewMode string
	CDNBase  string
	Password string
}

func (s *Service) UpdateSystemUser(args UpdateUserArgs) (UserView, error) {
	var u User
	if err := s.db.First(&u, args.ID).Error; err != nil {
		return UserView{}, fmt.Errorf("系统账号不存在")
	}
	if name := strings.TrimSpace(args.Username); name != "" && name != u.Username {
		if err := s.db.Where("username = ? AND id <> ?", name, u.ID).First(&User{}).Error; err == nil {
			return UserView{}, fmt.Errorf("系统账号 %q 已存在", name)
		}
		u.Username = name
		u.MCPToken = mcpTokenForUser(name)
	}
	if args.Password != "" {
		if len(args.Password) < 6 {
			return UserView{}, fmt.Errorf("密码长度至少 6 位")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(args.Password), bcrypt.DefaultCost)
		if err != nil {
			return UserView{}, err
		}
		u.PasswordHash = string(hash)
		u.MustSetPassword = false
	}
	if args.Email != nil {
		email, err := s.validateEmailUnique(*args.Email, u.ID)
		if err != nil {
			return UserView{}, err
		}
		u.Email = email
	}
	if args.IsAdmin != nil {
		u.IsAdmin = *args.IsAdmin
	}
	if args.Disabled != nil {
		// 禁止禁用最后一个管理员
		if u.IsAdmin && *args.Disabled {
			var admins int64
			_ = s.db.Model(&User{}).Where("is_admin = ? AND disabled = ?", true, false).Count(&admins)
			if admins <= 1 {
				return UserView{}, fmt.Errorf("不能禁用最后一个管理员账号")
			}
		}
		u.Disabled = *args.Disabled
	}
	if args.ViewMode == "list" || args.ViewMode == "grid" {
		u.ViewMode = args.ViewMode
	}
	if args.CDNBase != "" {
		u.CDNBase = strings.TrimSpace(args.CDNBase)
	}
	if err := s.db.Save(&u).Error; err != nil {
		return UserView{}, err
	}
	return userView(u), nil
}

func (s *Service) DeleteSystemUser(id uint) error {
	var u User
	if err := s.db.First(&u, id).Error; err != nil {
		return fmt.Errorf("系统账号不存在")
	}
	if u.IsAdmin {
		var admins int64
		_ = s.db.Model(&User{}).Where("is_admin = ?", true).Count(&admins)
		if admins <= 1 {
			return fmt.Errorf("不能删除最后一个管理员账号")
		}
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		for _, table := range []interface{}{&Asset{}, &Repository{}, &Account{}} {
			if err := tx.Where("user_id = ?", id).Delete(table).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&User{}, id).Error
	})
}

// SignSessionToken 生成带 HMAC 签名的会话令牌，格式为 base64(payload).hex(sig)。
// ttl 为 time.Duration（如 7*24*time.Hour），传秒数会导致会话立即过期。
func SignSessionToken(userID uint, ttl time.Duration) string {
	exp := time.Now().Add(ttl).Unix()
	payload := fmt.Sprintf("%d|%d|%d", userID, exp, time.Now().UnixNano())
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
	mac := hmac.New(sha256.New, []byte(sessionSecret()))
	mac.Write([]byte(encoded))
	return encoded + "." + hex.EncodeToString(mac.Sum(nil))
}

// VerifySessionToken 校验会话令牌并返回系统账号 ID（0 表示无效）。
func VerifySessionToken(token string) uint {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return 0
	}
	mac := hmac.New(sha256.New, []byte(sessionSecret()))
	mac.Write([]byte(parts[0]))
	want := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(want)) != 1 {
		return 0
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return 0
	}
	fields := strings.Split(string(raw), "|")
	if len(fields) != 3 {
		return 0
	}
	exp, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || exp < time.Now().Unix() {
		return 0
	}
	id, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil || id == 0 {
		return 0
	}
	return uint(id)
}
