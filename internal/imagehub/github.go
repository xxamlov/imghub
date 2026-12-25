package imagehub

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

// RepoRef 标识一次 GitHub 调用的目标仓库、分支与按次代理覆盖。
type RepoRef struct {
	Owner  string
	Repo   string
	Branch string
	Proxy  string
}

// AccountConfig 是一个 GitHub 账号对应的 API 连接参数（Token 与代理均来自数据库）。
type AccountConfig struct {
	Token            string
	APIBase          string
	ProxyURL         string
	ProxyUsername    string
	ProxyPassword    string
	JSDelivrBase     string
	CommitterName    string
	CommitterEmail   string
	HTTPTimeout      time.Duration
	GitDataThreshold int64
	// ProxyEnabled 可选：动态读取全局代理总开关；nil 表示始终允许代理。
	ProxyEnabled func() bool
}

// GitHubClient 封装单个 GitHub 账号的图床与仓库管理 REST API 调用。
//
// 写入策略：
//   - 小文件（<= GitDataThreshold，默认 1 MB）：Contents API，1~2 次请求，最轻。
//   - 大文件（> 1 MB）：Git Data API（blob -> tree -> commit -> ref），
//     绕开 Contents API GET 只能内联返回 1 MB 内容的历史限制，并可乐观并发重试。
//   - 任意策略在 Contents API 返回 too_large / 413 时自动降级到 Git Data API。
//   - 上传前先用 Git Blob SHA1 与远端对象比对，命中则零写入直接返回 URL。
type GitHubClient struct {
	cfg          AccountConfig
	client       *http.Client
	directClient *http.Client // 代理总开关关闭时使用，忽略环境变量代理
	proxyClients sync.Map     // proxyURL.String() -> *http.Client
}

// UploadResult 是 upload_image 工具返回给 MCP 客户端的结构。
type UploadResult struct {
	URL           string `json:"url"`                     // 常规为分支 URL；覆盖同名文件时改为 commit 固定 URL，避免 CDN 缓存旧内容
	BranchURL     string `json:"branch_url,omitempty"`    // 分支 URL（稳定地址，覆盖后可能被 CDN 缓存）
	ImmutableURL  string `json:"immutable_url,omitempty"` // 绑定 commit 的不可变 URL
	Path          string `json:"path"`
	SHA256        string `json:"sha256"`
	Size          int64  `json:"size"`
	MimeType      string `json:"mime_type"`
	Cached        bool   `json:"cached"` // true 表示内容已存在，未产生新提交
	Overwritten   bool   `json:"overwritten"` // true 表示覆盖了同名旧文件
	Commit        string `json:"commit,omitempty"`
	Strategy      string `json:"strategy"` // dedupe / contents / git-data
	ThumbnailURL  string `json:"thumbnail_url,omitempty"`
	ThumbnailPath string `json:"thumbnail_path,omitempty"`
}

// RepoInfo 是精简后的仓库信息（避免把 GitHub 完整响应塞满 MCP 上下文）。
type RepoInfo struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	SizeKB        int64  `json:"size_kb"`
	HTMLURL       string `json:"html_url"`
	Description   string `json:"description,omitempty"`
}

// CreateRepoResult 在创建仓库后附带可直接使用的 jsDelivr 基址与本地登记 ID。
type CreateRepoResult struct {
	RepoInfo
	CDNBase      string `json:"cdn_base"`
	RepositoryID uint   `json:"repository_id,omitempty"`
}

// FileInfo 是仓库内单个条目。
type FileInfo struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	SHA     string `json:"sha"`
	Size    int64  `json:"size"`
	Type    string `json:"type"`
	CDNURL  string `json:"cdn_url,omitempty"`
	HTMLURL string `json:"html_url,omitempty"`
}

// CreateDirectoryResult 是 create_directory 的执行结果。
type CreateDirectoryResult struct {
	Path        string `json:"path"`
	Placeholder string `json:"placeholder"`
	Commit      string `json:"commit,omitempty"`
	Created     bool   `json:"created"`
	Notice      string `json:"notice,omitempty"`
}

// DeleteResult 是 delete_file 的执行结果。
type DeleteResult struct {
	Deleted bool   `json:"deleted"`
	Path    string `json:"path"`
	Commit  string `json:"commit,omitempty"`
	Notice  string `json:"notice"`
}

func NewGitHubClient(cfg AccountConfig) *GitHubClient {
	if cfg.APIBase == "" {
		cfg.APIBase = "https://api.github.com"
	}
	if cfg.JSDelivrBase == "" {
		cfg.JSDelivrBase = "https://cdn.jsdelivr.net"
	}
	if cfg.CommitterName == "" {
		cfg.CommitterName = "imghub.redtea.top"
	}
	if cfg.CommitterEmail == "" {
		cfg.CommitterEmail = "noreply@imghub.redtea.top"
	}
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = 60 * time.Second
	}
	if cfg.GitDataThreshold <= 0 {
		cfg.GitDataThreshold = GitHubObjectGetMaxBytes
	}
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.MaxIdleConnsPerHost = 10
	base.MaxConnsPerHost = 20
	if u, err := ParseProxy(cfg.ProxyURL, cfg.ProxyUsername, cfg.ProxyPassword); err == nil && u != nil {
		base.Proxy = http.ProxyURL(u)
	} else {
		// 未显式配置代理时遵循标准 HTTP_PROXY / HTTPS_PROXY / NO_PROXY。
		base.Proxy = http.ProxyFromEnvironment
	}
	direct := http.DefaultTransport.(*http.Transport).Clone()
	direct.MaxIdleConnsPerHost = 10
	direct.MaxConnsPerHost = 20
	direct.Proxy = nil // 强制直连，忽略环境变量代理
	return &GitHubClient{
		cfg:          cfg,
		client:       &http.Client{Transport: base, Timeout: cfg.HTTPTimeout},
		directClient: &http.Client{Transport: direct, Timeout: cfg.HTTPTimeout},
	}
}

func (g *GitHubClient) resolveRef(ref RepoRef) RepoRef {
	if ref.Branch == "" {
		ref.Branch = "main"
	}
	return ref
}

// Upload 将已识别的图片写入指定仓库并返回 jsDelivr 链接。
func (g *GitHubClient) Upload(ctx context.Context, ref RepoRef, img DecodedImage, prefix string) (UploadResult, error) {
	ref = g.resolveRef(ref)
	objectPath, err := BuildNamedObjectPath(prefix, img.Name, img.Ext)
	if err != nil {
		return UploadResult{}, err
	}
	if objectPath == "" {
		objectPath, err = BuildObjectPath(prefix, img.SHA256, img.Ext)
		if err != nil {
			return UploadResult{}, err
		}
	}

	branchURL := g.jsDelivrURL(ref, ref.Branch, objectPath)
	result := UploadResult{
		Path:      objectPath,
		SHA256:    img.SHA256,
		Size:      int64(len(img.Data)),
		MimeType:  img.Mime,
		URL:       branchURL,
		BranchURL: branchURL,
	}

	// 1) 去重：GitHub 的 blob sha 就是 Git 对象 SHA1，内容一致则必然相同。
	// 使用 object media type，因此 1~100 MB 文件也能安全获取 sha（不返回 content）。
	existingSHA, exists, err := g.getBlobSHA(ctx, ref, objectPath)
	if err != nil {
		return UploadResult{}, err
	}
	if exists && existingSHA == img.BlobSHA {
		result.Cached = true
		result.Strategy = "dedupe"
		return result, nil
	}
	// 同名覆盖：jsDelivr 的分支 URL 会缓存最长 7 天且忽略查询参数，
	// 覆盖后返回 commit 固定 URL 作为主链接，确保立即可见新内容。
	overwritten := exists && existingSHA != "" && existingSHA != img.BlobSHA

	content := base64.StdEncoding.EncodeToString(img.Data)
	message := "chore(img-hub): upload " + path.Base(objectPath)

	var commitSHA string
	var strategy string
	if result.Size <= g.cfg.GitDataThreshold {
		commitSHA, err = g.putContents(ctx, ref, objectPath, content, existingSHA, message)
		if err != nil {
			var apiErr *apiError
			switch {
			case errors.As(err, &apiErr) && apiErr.isTooLarge():
				// 服务端仍判定过大时自动降级为 Git Data API。
				commitSHA, err = g.putGitData(ctx, ref, objectPath, content, img.BlobSHA, message)
				strategy = "git-data"
			case errors.As(err, &apiErr) && apiErr.isConflict():
				// 并发写入：重新读取远端 sha，若内容一致则视作去重命中，否则带 sha 重试一次。
				latestSHA, found, getErr := g.getBlobSHA(ctx, ref, objectPath)
				if getErr != nil {
					return UploadResult{}, getErr
				}
				if found && latestSHA == img.BlobSHA {
					result.Cached = true
					result.Strategy = "dedupe"
					return result, nil
				}
				overwritten = found && latestSHA != ""
				commitSHA, err = g.putContents(ctx, ref, objectPath, content, latestSHA, message)
				strategy = "contents"
			default:
				return UploadResult{}, err
			}
		} else {
			strategy = "contents"
		}
	} else {
		commitSHA, err = g.putGitData(ctx, ref, objectPath, content, img.BlobSHA, message)
		strategy = "git-data"
	}
	if err != nil {
		return UploadResult{}, err
	}

	result.Commit = commitSHA
	result.Strategy = strategy
	result.ImmutableURL = g.jsDelivrURL(ref, commitSHA, objectPath)
	if overwritten {
		result.Overwritten = true
		result.URL = result.ImmutableURL
	}
	return result, nil
}

// CreateDirectory 在仓库中创建目录。Git 不存空目录，因此写入 .gitkeep 占位文件。
// 重复创建幂等：占位文件已存在时直接返回 created=false，不产生新提交。
func (g *GitHubClient) CreateDirectory(ctx context.Context, ref RepoRef, dirPath string) (CreateDirectoryResult, error) {
	ref = g.resolveRef(ref)
	clean, err := SanitizePrefix(dirPath)
	if err != nil {
		return CreateDirectoryResult{}, err
	}
	if clean == "" {
		return CreateDirectoryResult{}, fmt.Errorf("目录路径不能为空")
	}
	placeholder := clean + "/.gitkeep"
	result := CreateDirectoryResult{Path: clean, Placeholder: placeholder,
		Notice: "Git 不存空目录，已写入 .gitkeep 占位文件"}

	existingSHA, exists, err := g.getBlobSHA(ctx, ref, placeholder)
	if err != nil {
		return CreateDirectoryResult{}, err
	}
	if exists {
		result.Created = false
		return result, nil
	}
	content := base64.StdEncoding.EncodeToString([]byte("# img-hub directory placeholder\n"))
	commit, err := g.putContents(ctx, ref, placeholder, content, existingSHA,
		fmt.Sprintf("chore(img-hub): create directory %s", clean))
	if err != nil {
		return CreateDirectoryResult{}, err
	}
	result.Commit = commit
	result.Created = true
	return result, nil
}

// ListRepos 列出当前 Token 可访问的仓库。
func (g *GitHubClient) ListRepos(ctx context.Context, proxy, visibility, sort string, perPage, page int) ([]RepoInfo, error) {
	if perPage <= 0 || perPage > 100 {
		perPage = 30
	}
	if page <= 0 {
		page = 1
	}
	q := url.Values{}
	q.Set("per_page", fmt.Sprint(perPage))
	q.Set("page", fmt.Sprint(page))
	q.Set("affiliation", "owner,collaborator,organization_member")
	if visibility != "" {
		q.Set("visibility", visibility)
	}
	if sort != "" {
		q.Set("sort", sort)
	}
	u := strings.TrimRight(g.cfg.APIBase, "/") + "/user/repos?" + q.Encode()

	var raw []struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
		Size          int64  `json:"size"`
		HTMLURL       string `json:"html_url"`
		Description   string `json:"description"`
	}
	_, err := g.doJSON(ctx, RepoRef{Proxy: proxy}, http.MethodGet, u, nil, "application/vnd.github+json", &raw)
	if err != nil {
		return nil, fmt.Errorf("列出仓库失败: %w", err)
	}
	out := make([]RepoInfo, 0, len(raw))
	for _, r := range raw {
		out = append(out, RepoInfo{
			FullName:      r.FullName,
			DefaultBranch: r.DefaultBranch,
			Private:       r.Private,
			SizeKB:        r.Size,
			HTMLURL:       r.HTMLURL,
			Description:   r.Description,
		})
	}
	return out, nil
}

// CreateRepo 创建仓库（默认自动初始化，保证默认分支存在、jsDelivr 可立即使用）。
func (g *GitHubClient) CreateRepo(ctx context.Context, proxy, org, name, description string, private, autoInit bool) (CreateRepoResult, error) {
	if err := validateRepoName(name); err != nil {
		return CreateRepoResult{}, err
	}
	var u string
	if org != "" {
		u = strings.TrimRight(g.cfg.APIBase, "/") + "/orgs/" + url.PathEscape(org) + "/repos"
	} else {
		u = strings.TrimRight(g.cfg.APIBase, "/") + "/user/repos"
	}
	var raw RepoInfo
	_, err := g.doJSON(ctx, RepoRef{Proxy: proxy}, http.MethodPost, u, map[string]interface{}{
		"name":        name,
		"description": description,
		"private":     private,
		"auto_init":   autoInit,
	}, "application/vnd.github+json", &raw)
	if err != nil {
		return CreateRepoResult{}, fmt.Errorf("创建仓库失败: %w", err)
	}
	return CreateRepoResult{
		RepoInfo: raw,
		CDNBase:  fmt.Sprintf("%s/gh/%s@%s", strings.TrimRight(g.cfg.JSDelivrBase, "/"), raw.FullName, raw.DefaultBranch),
	}, nil
}

// GetRepo 获取指定仓库详情。
func (g *GitHubClient) GetRepo(ctx context.Context, ref RepoRef) (RepoInfo, error) {
	ref = g.resolveRef(ref)
	var raw RepoInfo
	u := g.repoURL(ref, "")
	if _, err := g.doJSON(ctx, ref, http.MethodGet, u, nil, "application/vnd.github+json", &raw); err != nil {
		return RepoInfo{}, fmt.Errorf("获取仓库失败: %w", err)
	}
	return raw, nil
}

// BranchInfo 是仓库分支的精简信息。
type BranchInfo struct {
	Name string `json:"name"`
	SHA  string `json:"sha,omitempty"`
}

// ListBranches 列出仓库分支（前 100 个，足够 Web 分支标签使用）。
func (g *GitHubClient) ListBranches(ctx context.Context, ref RepoRef) ([]BranchInfo, error) {
	ref = g.resolveRef(ref)
	u := g.repoURL(ref, "/branches?per_page=100")
	var raw []struct {
		Name   string `json:"name"`
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	if _, err := g.doJSON(ctx, ref, http.MethodGet, u, nil, "application/vnd.github+json", &raw); err != nil {
		return nil, fmt.Errorf("列出分支失败: %w", err)
	}
	out := make([]BranchInfo, 0, len(raw))
	for _, b := range raw {
		if b.Name == "" {
			continue
		}
		out = append(out, BranchInfo{Name: b.Name, SHA: b.Commit.SHA})
	}
	return out, nil
}

// ListFiles 列出仓库目录内容（默认根目录，单次上限 1000 项）。
func (g *GitHubClient) ListFiles(ctx context.Context, ref RepoRef, dirPath string) ([]FileInfo, error) {
	ref = g.resolveRef(ref)
	dirPath = strings.Trim(dirPath, "/")
	if dirPath != "" {
		if _, err := SanitizePrefix(dirPath); err != nil {
			return nil, fmt.Errorf("目录路径非法: %w", err)
		}
	}
	u := g.repoURL(ref, "/contents")
	if dirPath != "" {
		u += "/" + escapePath(dirPath)
	}
	u += "?ref=" + url.QueryEscape(ref.Branch)

	var raw json.RawMessage
	if _, err := g.doJSON(ctx, ref, http.MethodGet, u, nil, "application/vnd.github+json", &raw); err != nil {
		return nil, fmt.Errorf("列出文件失败: %w", err)
	}
	type entry struct {
		Name    string `json:"name"`
		Path    string `json:"path"`
		SHA     string `json:"sha"`
		Size    int64  `json:"size"`
		Type    string `json:"type"`
		HTMLURL string `json:"html_url"`
	}
	var entries []entry
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &entries); err != nil {
			return nil, fmt.Errorf("解析目录列表失败: %w", err)
		}
	} else if len(trimmed) > 0 && trimmed[0] == '{' {
		var one entry
		if err := json.Unmarshal(trimmed, &one); err != nil {
			return nil, fmt.Errorf("解析文件信息失败: %w", err)
		}
		entries = append(entries, one)
	}

	out := make([]FileInfo, 0, len(entries))
	for _, e := range entries {
		// .gitkeep 只是空目录占位文件，不暴露给用户。
		if e.Name == ".gitkeep" {
			continue
		}
		item := FileInfo{
			Name:    e.Name,
			Path:    e.Path,
			SHA:     e.SHA,
			Size:    e.Size,
			Type:    e.Type,
			HTMLURL: e.HTMLURL,
		}
		if item.Type == "file" && item.Path != "" {
			item.CDNURL = g.jsDelivrURL(ref, ref.Branch, item.Path)
		}
		out = append(out, item)
	}
	return out, nil
}

// DeleteFile 删除仓库中的指定文件（Contents API DELETE，需要文件 blob sha）。
func (g *GitHubClient) DeleteFile(ctx context.Context, ref RepoRef, path, message string) (DeleteResult, error) {
	ref = g.resolveRef(ref)
	path = strings.Trim(path, "/")
	if path == "" {
		return DeleteResult{}, fmt.Errorf("path 不能为空")
	}
	if _, err := SanitizePrefix(path); err != nil {
		return DeleteResult{}, fmt.Errorf("文件路径非法: %w", err)
	}
	sha, exists, err := g.getBlobSHA(ctx, ref, path)
	if err != nil {
		return DeleteResult{}, err
	}
	if !exists {
		return DeleteResult{}, fmt.Errorf("文件不存在: %s", path)
	}
	if message == "" {
		message = fmt.Sprintf("chore(img-hub): delete %s", path)
	}
	var resp struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	u := g.repoURL(ref, "/contents/"+escapePath(path))
	_, err = g.doJSON(ctx, ref, http.MethodDelete, u, map[string]interface{}{
		"message": message,
		"sha":     sha,
		"branch":  ref.Branch,
	}, "application/vnd.github+json", &resp)
	if err != nil {
		return DeleteResult{}, fmt.Errorf("删除文件失败: %w", err)
	}
	return DeleteResult{
		Deleted: true,
		Path:    path,
		Commit:  resp.Commit.SHA,
		Notice:  "jsDelivr 已缓存的文件可能仍可访问，同名重新上传需等待 CDN 缓存过期",
	}, nil
}

// DeleteDirectory 通过 Git Data API 在单次 commit 中删除整个目录（含所有子目录与文件）。
func (g *GitHubClient) DeleteDirectory(ctx context.Context, ref RepoRef, dirPath, message string) (DeleteResult, error) {
	ref = g.resolveRef(ref)
	dirPath = strings.Trim(dirPath, "/")
	if dirPath == "" {
		return DeleteResult{}, fmt.Errorf("目录路径不能为空")
	}
	if _, err := SanitizePrefix(dirPath); err != nil {
		return DeleteResult{}, fmt.Errorf("目录路径非法: %w", err)
	}
	if message == "" {
		message = fmt.Sprintf("chore(img-hub): delete directory %s", dirPath)
	}

	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(100<<attempt) * time.Millisecond
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return DeleteResult{}, ctx.Err()
			case <-timer.C:
			}
		}

		// 1. 读取分支 HEAD commit。
		refPath := "/git/ref/heads/" + escapePath(ref.Branch)
		var refResp struct {
			Object struct {
				SHA string `json:"sha"`
			} `json:"object"`
		}
		_, err := g.doJSON(ctx, ref, http.MethodGet, g.repoURL(ref, refPath), nil, "application/vnd.github+json", &refResp)
		if err != nil {
			var apiErr *apiError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
				refPath = "/git/refs/heads/" + escapePath(ref.Branch)
				_, err = g.doJSON(ctx, ref, http.MethodGet, g.repoURL(ref, refPath), nil, "application/vnd.github+json", &refResp)
			}
			if err != nil {
				return DeleteResult{}, fmt.Errorf("读取分支 %s 失败: %w", ref.Branch, err)
			}
		}
		headSHA := refResp.Object.SHA
		if headSHA == "" {
			return DeleteResult{}, fmt.Errorf("分支 %s 没有有效的 HEAD commit", ref.Branch)
		}

		// 2. 读取 HEAD 对应的 tree SHA。
		var commitResp struct {
			Tree struct {
				SHA string `json:"sha"`
			} `json:"tree"`
		}
		if _, err := g.doJSON(ctx, ref, http.MethodGet, g.repoURL(ref, "/git/commits/"+headSHA), nil, "application/vnd.github+json", &commitResp); err != nil {
			return DeleteResult{}, fmt.Errorf("读取 commit %s 失败: %w", headSHA, err)
		}
		baseTree := commitResp.Tree.SHA
		if baseTree == "" {
			return DeleteResult{}, fmt.Errorf("commit %s 没有有效的 tree", headSHA)
		}

		// 3. 递归读取 tree，确认目录存在；sha 为 null 表示删除该目录子树。
		var treeResp struct {
			Tree []struct {
				Path string `json:"path"`
				Type string `json:"type"`
			} `json:"tree"`
			Truncated bool `json:"truncated"`
		}
		if _, err := g.doJSON(ctx, ref, http.MethodGet, g.repoURL(ref, "/git/trees/"+baseTree)+"?recursive=1", nil, "application/vnd.github+json", &treeResp); err != nil {
			return DeleteResult{}, fmt.Errorf("读取 git tree 失败: %w", err)
		}
		if treeResp.Truncated {
			return DeleteResult{}, fmt.Errorf("仓库目录树过大，无法安全删除目录")
		}
		found := false
		for _, entry := range treeResp.Tree {
			if entry.Path == dirPath && entry.Type == "tree" {
				found = true
				break
			}
		}
		if !found {
			return DeleteResult{}, fmt.Errorf("目录不存在: %s", dirPath)
		}

		// 4. 基于 base_tree 创建删除该目录的新 tree。
		var newTreeResp struct {
			SHA string `json:"sha"`
		}
		treeBody := map[string]interface{}{
			"base_tree": baseTree,
			"tree": []map[string]interface{}{{
				"path": dirPath,
				"mode": "040000",
				"type": "tree",
				"sha":  nil,
			}},
		}
		if _, err := g.doJSON(ctx, ref, http.MethodPost, g.repoURL(ref, "/git/trees"), treeBody, "application/vnd.github+json", &newTreeResp); err != nil {
			return DeleteResult{}, fmt.Errorf("创建删除目录的 git tree 失败: %w", err)
		}

		// 5. 创建新 commit 并非强制更新 ref（冲突时基于新 HEAD 重试）。
		var newCommitResp struct {
			SHA string `json:"sha"`
		}
		commitBody := map[string]interface{}{
			"message":   message,
			"tree":      newTreeResp.SHA,
			"parents":   []string{headSHA},
			"committer": map[string]string{"name": g.cfg.CommitterName, "email": g.cfg.CommitterEmail},
		}
		if _, err := g.doJSON(ctx, ref, http.MethodPost, g.repoURL(ref, "/git/commits"), commitBody, "application/vnd.github+json", &newCommitResp); err != nil {
			return DeleteResult{}, fmt.Errorf("创建 git commit 失败: %w", err)
		}
		_, err = g.doJSON(ctx, ref, http.MethodPatch, g.repoURL(ref, "/git/refs/heads/"+escapePath(ref.Branch)), map[string]interface{}{
			"sha":   newCommitResp.SHA,
			"force": false,
		}, "application/vnd.github+json", nil)
		if err == nil {
			return DeleteResult{
				Deleted: true,
				Path:    dirPath,
				Commit:  newCommitResp.SHA,
				Notice:  "目录及其全部子文件已在一次提交中删除；jsDelivr 已缓存的内容可能仍可访问",
			}, nil
		}
		lastErr = err
		var apiErr *apiError
		if !errors.As(err, &apiErr) || !apiErr.isConflict() {
			return DeleteResult{}, fmt.Errorf("更新分支 ref 失败: %w", err)
		}
	}
	return DeleteResult{}, fmt.Errorf("删除目录冲突重试 %d 次仍失败: %w", maxAttempts, lastErr)
}

func (g *GitHubClient) jsDelivrURL(ref RepoRef, revision, objectPath string) string {
	base := strings.TrimRight(g.cfg.JSDelivrBase, "/")
	return fmt.Sprintf("%s/gh/%s/%s@%s/%s", base, ref.Owner, ref.Repo, revision, escapePath(objectPath))
}

// escapePath 逐段转义，保留目录分隔符 '/'，适配 Contents API 与 CDN URL。
func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func (g *GitHubClient) repoURL(ref RepoRef, suffix string) string {
	return strings.TrimRight(g.cfg.APIBase, "/") + "/repos/" + ref.Owner + "/" + ref.Repo + suffix
}

func validateRepoName(name string) error {
	if name == "" {
		return fmt.Errorf("仓库名不能为空")
	}
	for _, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
			return fmt.Errorf("仓库名只允许字母、数字、-、_、.: %q", name)
		}
	}
	return nil
}

// getBlobSHA 返回远端文件当前的 Git blob SHA。
// Accept: application/vnd.github.object+json 可绕过 1 MB content 限制，只取元数据。
func (g *GitHubClient) getBlobSHA(ctx context.Context, ref RepoRef, objectPath string) (string, bool, error) {
	u := g.repoURL(ref, "/contents/"+escapePath(objectPath)) + "?ref=" + url.QueryEscape(ref.Branch)
	var resp struct {
		SHA string `json:"sha"`
	}
	status, err := g.doJSON(ctx, ref, http.MethodGet, u, nil, "application/vnd.github.object+json", &resp)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			return "", false, nil
		}
		return "", false, fmt.Errorf("查询远端文件失败: %w", err)
	}
	if status != http.StatusOK || resp.SHA == "" {
		return "", false, fmt.Errorf("查询远端文件返回异常状态 %d", status)
	}
	return resp.SHA, true, nil
}

// putContents 使用 Contents API 创建/更新文件，返回新 commit SHA。
func (g *GitHubClient) putContents(ctx context.Context, ref RepoRef, objectPath, content, existingSHA, message string) (string, error) {
	body := map[string]interface{}{
		"message": message,
		"content": content,
		"branch":  ref.Branch,
		"committer": map[string]string{
			"name":  g.cfg.CommitterName,
			"email": g.cfg.CommitterEmail,
		},
	}
	if existingSHA != "" {
		body["sha"] = existingSHA
	}

	var resp struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	u := g.repoURL(ref, "/contents/"+escapePath(objectPath))
	if _, err := g.doJSON(ctx, ref, http.MethodPut, u, body, "application/vnd.github+json", &resp); err != nil {
		return "", err
	}
	if resp.Commit.SHA == "" {
		return "", fmt.Errorf("Contents API 未返回 commit sha")
	}
	return resp.Commit.SHA, nil
}

// putGitData 通过底层 Git Data API 写入文件（blob -> tree -> commit -> ref）。
// 更新 ref 时使用 force=false 实现乐观并发；冲突时基于最新 HEAD 重建 tree 并重试。
func (g *GitHubClient) putGitData(ctx context.Context, ref RepoRef, objectPath, content, blobSHA, message string) (string, error) {
	// 1. 创建 blob（Git 对象按 SHA1 寻址，重复上传天然幂等）。
	var blobResp struct {
		SHA string `json:"sha"`
	}
	blobBody := map[string]string{"content": content, "encoding": "base64"}
	if _, err := g.doJSON(ctx, ref, http.MethodPost, g.repoURL(ref, "/git/blobs"), blobBody, "application/vnd.github+json", &blobResp); err != nil {
		return "", fmt.Errorf("创建 git blob 失败: %w", err)
	}
	if blobResp.SHA != blobSHA {
		return "", fmt.Errorf("git blob sha 校验失败: 期望 %s，实际 %s", blobSHA, blobResp.SHA)
	}

	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(100<<attempt) * time.Millisecond
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", ctx.Err()
			case <-timer.C:
			}
		}

		// 2. 读取分支 HEAD。
		refPath := "/git/ref/heads/" + escapePath(ref.Branch)
		var refResp struct {
			Object struct {
				SHA string `json:"sha"`
			} `json:"object"`
		}
		_, err := g.doJSON(ctx, ref, http.MethodGet, g.repoURL(ref, refPath), nil, "application/vnd.github+json", &refResp)
		if err != nil {
			var apiErr *apiError
			// 兼容部分 GitHub Enterprise / 旧版 API 路径 /git/refs/heads/*
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
				refPath = "/git/refs/heads/" + escapePath(ref.Branch)
				_, err = g.doJSON(ctx, ref, http.MethodGet, g.repoURL(ref, refPath), nil, "application/vnd.github+json", &refResp)
			}
			if err != nil {
				return "", fmt.Errorf("读取分支 %s 失败: %w", ref.Branch, err)
			}
		}
		headSHA := refResp.Object.SHA
		if headSHA == "" {
			return "", fmt.Errorf("分支 %s 没有有效的 HEAD commit", ref.Branch)
		}

		// 3. 取 HEAD 对应的 tree 作为 base_tree。
		var commitResp struct {
			Tree struct {
				SHA string `json:"sha"`
			} `json:"tree"`
		}
		if _, err := g.doJSON(ctx, ref, http.MethodGet, g.repoURL(ref, "/git/commits/"+headSHA), nil, "application/vnd.github+json", &commitResp); err != nil {
			return "", fmt.Errorf("读取 commit %s 失败: %w", headSHA, err)
		}

		// 4. 基于 base_tree 生成只改目标路径的新 tree。
		var treeResp struct {
			SHA string `json:"sha"`
		}
		treeBody := map[string]interface{}{
			"base_tree": commitResp.Tree.SHA,
			"tree": []map[string]string{{
				"path": objectPath,
				"mode": "100644",
				"type": "blob",
				"sha":  blobSHA,
			}},
		}
		if _, err := g.doJSON(ctx, ref, http.MethodPost, g.repoURL(ref, "/git/trees"), treeBody, "application/vnd.github+json", &treeResp); err != nil {
			return "", fmt.Errorf("创建 git tree 失败: %w", err)
		}

		// 5. 创建新 commit。
		var newCommitResp struct {
			SHA string `json:"sha"`
		}
		commitBody := map[string]interface{}{
			"message":   message,
			"tree":      treeResp.SHA,
			"parents":   []string{headSHA},
			"committer": map[string]string{"name": g.cfg.CommitterName, "email": g.cfg.CommitterEmail},
		}
		if _, err := g.doJSON(ctx, ref, http.MethodPost, g.repoURL(ref, "/git/commits"), commitBody, "application/vnd.github+json", &newCommitResp); err != nil {
			return "", fmt.Errorf("创建 git commit 失败: %w", err)
		}

		// 6. 非强制更新 ref（PATCH 路径为复数 /git/refs/...），遇到并发写入时重试。
		patchRefPath := "/git/refs/heads/" + escapePath(ref.Branch)
		_, err = g.doJSON(ctx, ref, http.MethodPatch, g.repoURL(ref, patchRefPath), map[string]interface{}{
			"sha":   newCommitResp.SHA,
			"force": false,
		}, "application/vnd.github+json", nil)
		if err == nil {
			return newCommitResp.SHA, nil
		}
		lastErr = err
		var apiErr *apiError
		if !errors.As(err, &apiErr) || !apiErr.isConflict() {
			return "", fmt.Errorf("更新分支 ref 失败: %w", err)
		}
	}
	return "", fmt.Errorf("更新分支 ref 冲突重试 %d 次仍失败: %w", maxAttempts, lastErr)
}

type apiError struct {
	Status  int    `json:"-"`
	Message string `json:"message"`
	Errors  []struct {
		Resource string `json:"resource"`
		Field    string `json:"field"`
		Code     string `json:"code"`
		Message  string `json:"message"`
	} `json:"errors"`
}

func (e *apiError) Error() string {
	if len(e.Errors) > 0 {
		return fmt.Sprintf("GitHub API %d: %s (%s)", e.Status, e.Message, e.Errors[0].Code)
	}
	return fmt.Sprintf("GitHub API %d: %s", e.Status, e.Message)
}

func (e *apiError) isTooLarge() bool {
	if e.Status == http.StatusRequestEntityTooLarge {
		return true
	}
	msg := strings.ToLower(e.Message)
	if strings.Contains(msg, "too large") || strings.Contains(msg, "exceeds") {
		return true
	}
	for _, item := range e.Errors {
		if item.Code == "too_large" || strings.Contains(strings.ToLower(item.Message), "too large") {
			return true
		}
	}
	return false
}

func (e *apiError) isConflict() bool {
	if e.Status == http.StatusConflict {
		return true
	}
	if e.Status == http.StatusUnprocessableEntity {
		msg := strings.ToLower(e.Message)
		return strings.Contains(msg, "sha") || strings.Contains(msg, "update") || strings.Contains(msg, "fast forward")
	}
	return false
}

// doJSON 统一发送 GitHub API 请求并解析错误，按 ref.Proxy 选择 HTTP 客户端。
func (g *GitHubClient) doJSON(ctx context.Context, ref RepoRef, method, u string, body interface{}, accept string, out interface{}) (int, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("Authorization", "Bearer "+g.cfg.Token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "img-hub")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	client, err := g.clientForProxy(ref.Proxy)
	if err != nil {
		return 0, fmt.Errorf("代理配置错误: %w", err)
	}
	// 代理隧道抖动时 HTTPS GET 可能瞬时返回 unexpected EOF；幂等请求有限重试。
	const maxAttempts = 3
	var resp *http.Response
	for attempt := 0; attempt < maxAttempts; attempt++ {
		resp, err = client.Do(req)
		if err == nil {
			break
		}
		if (method != http.MethodGet && method != http.MethodHead) ||
			!isTransientNetworkErr(ctx, err) || attempt == maxAttempts-1 {
			break
		}
		if tr, ok := client.Transport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(time.Duration(150<<attempt) * time.Millisecond):
		}
	}
	if err != nil {
		if g.cfg.ProxyEnabled == nil || g.cfg.ProxyEnabled() {
			if p := ProxySummary(activeProxy(ref.Proxy, g.cfg.ProxyURL)); p != "" {
				return 0, fmt.Errorf("GitHub 请求失败 (via proxy %s): %w", p, err)
			}
		}
		return 0, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &apiError{Status: resp.StatusCode, Message: strings.TrimSpace(string(raw))}
		var parsed apiError
		if json.Unmarshal(raw, &parsed) == nil && parsed.Message != "" {
			apiErr.Message = parsed.Message
			apiErr.Errors = parsed.Errors
		}
		return resp.StatusCode, apiErr
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, fmt.Errorf("解析 GitHub 响应失败: %w", err)
		}
	}
	return resp.StatusCode, nil
}

func isTransientNetworkErr(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "eof") || strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "broken pipe") || strings.Contains(msg, "connection aborted") ||
		strings.Contains(msg, "timeout")
}
