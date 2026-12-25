package web_test

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/html"

	"img-hub/internal/imagehub"
	"img-hub/internal/imagehub/web"
)

func samplePNG() []byte {
	return append([]byte("\x89PNG\r\n\x1a\n"), []byte("web-ui-test-png")...)
}

func blobSHA(data []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

var repoPathRe = regexp.MustCompile(`^/repos/([^/]+)/([^/]+)$`)

// repoCtx 是 Web 层唯一的目标来源：地址栏 owner/repo。无此参数时页面不选中任何仓库。
const repoCtx = "?owner=acme&repo=pics"

type fakeGitHub struct {
	mu      sync.Mutex
	files   map[string][]byte
	commits int
	URL     string
}

func newFakeGitHub() *fakeGitHub {
	return &fakeGitHub{files: map[string][]byte{
		"existing.png": samplePNG(),
	}}
}

func (m *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == "/repos/acme/pics":
		fmt.Fprint(w, `{"full_name":"acme/pics","default_branch":"main","private":false,"size":12,"html_url":"https://github.com/acme/pics","description":"图床"}`)
	case r.Method == http.MethodGet && p == "/repos/acme/pics/branches":
		fmt.Fprint(w, `[{"name":"main","commit":{"sha":"head-1"}},{"name":"dev","commit":{"sha":"head-2"}}]`)
	case r.Method == http.MethodGet && p == "/user/repos":
		fmt.Fprint(w, `[{"full_name":"acme/pics","default_branch":"main","private":false,"size":12,"html_url":"https://github.com/acme/pics"}]`)
	case r.Method == http.MethodPost && p == "/user/repos":
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		name, _ := body["name"].(string)
		fmt.Fprintf(w, `{"full_name":"acme/%s","default_branch":"main","private":false,"size":0,"html_url":"https://github.com/acme/%s"}`, name, name)
	case r.Method == http.MethodGet && repoPathRe.MatchString(p):
		// 通用仓库默认分支探测（供批量登记任意 owner/repo 使用）
		m := repoPathRe.FindStringSubmatch(p)
		fmt.Fprintf(w, `{"full_name":"%s/%s","default_branch":"main","private":false,"size":1,"html_url":"https://github.com/%s/%s"}`, m[1], m[2], m[1], m[2])
	case strings.HasPrefix(p, "/repos/acme/pics/contents"):
		if r.URL.Query().Get("ref") == "gh-pages" {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"No commit found for the ref gh-pages"}`)
			return
		}
		rest := strings.TrimPrefix(p, "/repos/acme/pics/contents")
		rest = strings.Trim(rest, "/")
		switch r.Method {
		case http.MethodGet:
			if rest != "" {
				if data, ok := m.files[rest]; ok {
					fmt.Fprintf(w, `{"type":"file","name":%q,"path":%q,"sha":%q,"size":%d}`,
						rest[strings.LastIndex(rest, "/")+1:], rest, blobSHA(data), len(data))
					return
				}
				isDir := false
				for p := range m.files {
					if strings.HasPrefix(p, rest+"/") {
						isDir = true
						break
					}
				}
				if !isDir {
					w.WriteHeader(http.StatusNotFound)
					fmt.Fprint(w, `{"message":"Not Found"}`)
					return
				}
			}
			seen := map[string]bool{}
			out := []map[string]interface{}{}
			for path, data := range m.files {
				if rest != "" && !strings.HasPrefix(path, rest+"/") {
					continue
				}
				rel := strings.TrimPrefix(strings.TrimPrefix(path, rest), "/")
				if idx := strings.Index(rel, "/"); idx >= 0 {
					name := rel[:idx]
					full := name
					if rest != "" {
						full = rest + "/" + name
					}
					if !seen[full] {
						seen[full] = true
						out = append(out, map[string]interface{}{"type": "dir", "name": name, "path": full})
					}
					continue
				}
				if rel != "" {
					out = append(out, map[string]interface{}{
						"type": "file", "name": rel, "path": path, "sha": blobSHA(data), "size": len(data),
					})
				}
			}
			_ = json.NewEncoder(w).Encode(out)
		case http.MethodPut:
			var body struct {
				Content string `json:"content"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			data, err := base64.StdEncoding.DecodeString(body.Content)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			m.files[rest] = data
			m.commits++
			fmt.Fprintf(w, `{"commit":{"sha":"commit-%d"}}`, m.commits)
		case http.MethodDelete:
			delete(m.files, rest)
			m.commits++
			fmt.Fprintf(w, `{"commit":{"sha":"commit-%d"}}`, m.commits)
		}
	case r.Method == http.MethodGet && (p == "/repos/acme/pics/git/ref/heads/main" || p == "/repos/acme/pics/git/refs/heads/main"):
		fmt.Fprint(w, `{"object":{"sha":"head-1"}}`)
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/repos/acme/pics/git/commits/"):
		fmt.Fprint(w, `{"tree":{"sha":"base-tree"}}`)
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/repos/acme/pics/git/trees/"):
		entries := []map[string]string{}
		dirs := map[string]bool{}
		for path := range m.files {
			entries = append(entries, map[string]string{"path": path, "type": "blob"})
			if i := strings.Index(path, "/"); i >= 0 {
				dirs[path[:i]] = true
			}
		}
		for d := range dirs {
			entries = append(entries, map[string]string{"path": d, "type": "tree"})
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"tree": entries, "truncated": false})
	case r.Method == http.MethodPost && p == "/repos/acme/pics/git/trees":
		var body struct {
			Tree []struct {
				Path string      `json:"path"`
				SHA  interface{} `json:"sha"`
			} `json:"tree"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, e := range body.Tree {
			if e.SHA == nil {
				for path := range m.files {
					if path == e.Path || strings.HasPrefix(path, e.Path+"/") {
						delete(m.files, path)
					}
				}
			}
		}
		fmt.Fprint(w, `{"sha":"new-tree"}`)
	case r.Method == http.MethodPost && p == "/repos/acme/pics/git/commits":
		m.commits++
		fmt.Fprintf(w, `{"sha":"commit-%d"}`, m.commits)
	case r.Method == http.MethodPatch && p == "/repos/acme/pics/git/refs/heads/main":
		fmt.Fprint(w, `{"ref":"refs/heads/main"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func setup(t *testing.T, authToken string) (*gin.Engine, *fakeGitHub) {
	r, fake, _ := setupWithService(t, authToken)
	return r, fake
}

func setupWithService(t *testing.T, authToken string) (*gin.Engine, *fakeGitHub, *imagehub.Service) {
	return setupWithSeed(t, authToken, true)
}

func setupWithSeed(t *testing.T, authToken string, seed bool) (*gin.Engine, *fakeGitHub, *imagehub.Service) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	fake := newFakeGitHub()
	api := httptest.NewServer(fake)
	fake.URL = api.URL
	t.Cleanup(api.Close)

	cfg := imagehub.Config{
		DBPath:           t.TempDir() + "/test.db",
		MaxBytes:         20 << 20,
		GitDataThreshold: 1 << 20, JSDelivrBase: "https://cdn.jsdelivr.net",
		MCPPath: "/mcp", AuthToken: authToken, HTTPTimeout: 5 * time.Second,
	}
	svc, err := imagehub.NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if seed {
		// 测试数据归属默认管理员（ID=1），与 Web 请求注入的系统账号上下文一致
		ctx := imagehub.WithUserID(context.Background(), 1)
		if _, err := svc.CreateAccount(ctx, imagehub.CreateAccountArgs{
			Name: "work", Token: "test-token", APIBase: api.URL,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.CreateRepository(ctx, imagehub.CreateRepositoryArgs{
			URL: "https://github.com/acme/pics",
		}); err != nil {
			t.Fatal(err)
		}
	}
	r := gin.New()
	web.Mount(r, svc, cfg)
	svc.MountMCP(r)
	return r, fake, svc
}

func do(r *gin.Engine, method, target string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestWebIndexAndStatic(t *testing.T) {
	r, _ := setup(t, "")
	w := do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET / = %d: %s", w.Code, w.Body.String())
	}
	html := w.Body.String()
	for _, want := range []string{
		"/static/htmx.min.js", "/static/app.css", "/static/app.js",
		"ctx-form", "upload-form", "files-panel", "existing.png",
		"https://cdn.jsdelivr.net/gh/acme/pics@main/existing.png",
		"acme/pics", "资源导航", "nav-tree", "branch-tabs", "data-branch=\"main\"", "data-branch=\"dev\"",
		"id=\"modal-mkdir\"", "新建目录", "id=\"settings-modal\"", "data-modal-open=\"settings-modal\"",
		"data-settings-tab=\"proxy\"", "data-settings-tab=\"convert\"", "data-settings-tab=\"runtime\"",
		"data-settings-pane=\"proxy\"", "data-settings-pane=\"convert\"", "data-settings-pane=\"runtime\"",
		`name="urls"`, `id="repo-urls-input"`, "nav-leaf-del", "id=\"repo-form-error\"", "id=\"account-form-error\"",
		"id=\"mkdir-form-error\"", "id=\"account-edit-form-error\"",
		"id=\"ctx-page\"", `id="upload-btn" disabled`, `data-view-mode="grid"`, `data-view-mode="list"`,
		"modal-heading", "modal-icon", "modal-body", "modal-foot", `data-modal-close`,
		"settings-shell", "settings-tabs", "settings-panes", "mkdir-current-path",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("首页缺少 %q", want)
		}
	}
	for _, gone := range []string{`id="repo-card"`, `id="github-repos-panel"`, "active-mark", "+ 登记仓库",
		`name="api_base"`, "账号代理", "GitHub API 地址", "链接生成器", "文件浏览器", `name="activate"`} {
		if strings.Contains(html, gone) {
			t.Fatalf("首页仍包含已移除的区块 %q", gone)
		}
	}
	for _, asset := range []string{"/static/htmx.min.js", "/static/app.css", "/static/app.js"} {
		w := do(r, http.MethodGet, asset, nil, "")
		if w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Fatalf("静态资源 %s = %d (%d bytes)", asset, w.Code, w.Body.Len())
		}
	}
}

func TestWebUploadAndDelete(t *testing.T) {
	r, fake := setup(t, "")
	png := samplePNG()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("files", "test.png")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(png)
	mw.WriteField("path", "images")
	mw.WriteField("owner", "acme")
	mw.WriteField("repo", "pics")
	mw.Close()

	w := do(r, http.MethodPost, "/app/upload", &buf, mw.FormDataContentType())
	if w.Code != http.StatusOK {
		t.Fatalf("upload = %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "images/test.png") {
		t.Fatalf("上传结果未保留原始文件名 test.png: %s", body[:min(len(body), 600)])
	}
	if !strings.Contains(body, "hx-swap-oob=\"outerHTML\"") || !strings.Contains(body, "upload-results") {
		t.Fatal("上传结果缺少 oob 文件列表刷新")
	}
	fake.mu.Lock()
	_, ok := fake.files["images/test.png"]
	fake.mu.Unlock()
	if !ok {
		t.Fatal("mock GitHub 未收到文件内容")
	}

	form := url.Values{"target": {"images/test.png"}, "path": {"images"}, "owner": {"acme"}, "repo": {"pics"}}
	w = do(r, http.MethodPost, "/app/delete", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "已删除") {
		t.Fatalf("delete = %d: %s", w.Code, w.Body.String())
	}
	fake.mu.Lock()
	_, exists := fake.files["images/test.png"]
	fake.mu.Unlock()
	if exists {
		t.Fatal("文件未被删除")
	}
}

func TestWebNavigatorAndBranches(t *testing.T) {
	r, _ := setup(t, "")
	w := do(r, http.MethodGet, "/app/navigator"+repoCtx, nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "acme/pics") {
		t.Fatalf("GET /app/navigator = %d: %s", w.Code, w.Body.String())
	}
	for _, gone := range []string{"/ui/github-repos", "frag_repo_card.html", "链接生成器"} {
		if strings.Contains(w.Body.String(), gone) {
			t.Fatalf("导航面板仍引用已移除区块 %q", gone)
		}
	}
	w = do(r, http.MethodGet, "/app/files"+repoCtx, nil, "")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "branch-tabs") ||
		!strings.Contains(body, `data-branch="main"`) || !strings.Contains(body, `data-branch="dev"`) {
		t.Fatalf("文件浏览器分支标签异常: %d %s", w.Code, body)
	}
}

func TestWebAuth(t *testing.T) {
	r, _ := setup(t, "s3cret")
	w := do(r, http.MethodGet, "/app/upload", nil, "")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/login" {
		t.Fatalf("未登录应跳转登录页，实际 %d", w.Code)
	}
	w = do(r, http.MethodPost, "/app/login", strings.NewReader("token=wrong"), "application/x-www-form-urlencoded")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("错误令牌应返回 401，实际 %d", w.Code)
	}
	w = do(r, http.MethodPost, "/app/login", strings.NewReader("token=s3cret"), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound {
		t.Fatalf("正确令牌应跳转首页，实际 %d", w.Code)
	}
	cookie := w.Result().Cookies()[0]
	req := httptest.NewRequest(http.MethodGet, "/app/upload", nil)
	req.AddCookie(cookie)
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("携带 cookie 访问首页 = %d", res.Code)
	}
}

func TestWebMkdirAndCDN(t *testing.T) {
	r, fake := setup(t, "")
	form := url.Values{"dir": {"blog/2026"}, "owner": {"acme"}, "repo": {"pics"}, "ref": {"main"}}
	w := do(r, http.MethodPost, "/app/mkdir", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "blog") {
		t.Fatalf("mkdir = %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("HX-Trigger") != `{"modal-close":"modal-mkdir"}` {
		t.Fatalf("mkdir 成功应触发关闭弹窗事件: %q", w.Header().Get("HX-Trigger"))
	}
	fake.mu.Lock()
	_, ok := fake.files["blog/2026/.gitkeep"]
	fake.mu.Unlock()
	if !ok {
		t.Fatal("新建目录未写入 .gitkeep 占位文件")
	}

	// 重复创建幂等
	w = do(r, http.MethodPost, "/app/mkdir", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "已存在") {
		t.Fatalf("重复创建应提示已存在: %s", w.Body.String())
	}
	if w.Header().Get("HX-Trigger") != `{"modal-close":"modal-mkdir"}` {
		t.Fatal("目录已存在也应关闭弹窗")
	}

	// 失败时保留弹窗展示错误，不下发关闭事件
	badForm := url.Values{"dir": {".."}, "owner": {"acme"}, "repo": {"pics"}, "ref": {"main"}}
	w = do(r, http.MethodPost, "/app/mkdir", strings.NewReader(badForm.Encode()), "application/x-www-form-urlencoded")
	if w.Header().Get("HX-Trigger") != "" || !strings.Contains(w.Body.String(), `id="mkdir-form-error"`) {
		t.Fatalf("mkdir 失败应保留弹窗错误而不关闭: trigger=%q body=%s", w.Header().Get("HX-Trigger"), w.Body.String()[:min(len(w.Body.String()), 500)])
	}

	// CDN 镜像切换
	cdnForm := url.Values{"cdn_base": {"https://cdn.jsdmirror.com"}}
	w = do(r, http.MethodPost, "/app/settings/cdn", strings.NewReader(cdnForm.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || w.Header().Get("HX-Refresh") != "true" {
		t.Fatalf("CDN 切换 = %d %s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "")
	if !strings.Contains(w.Body.String(), "https://cdn.jsdmirror.com/gh/acme/pics@main/existing.png") {
		t.Fatal("首页文件链接未使用新 CDN 镜像")
	}

	// 非法基址应拒绝
	bad := url.Values{"cdn_base": {"ftp://bad"}}
	w = do(r, http.MethodPost, "/app/settings/cdn", strings.NewReader(bad.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "alert-error") {
		t.Fatalf("非法 CDN 基址未被拒绝: %s", w.Body.String())
	}
}

func TestWebAccountAndRepositoryFlow(t *testing.T) {
	r, fake, _ := setupWithSeed(t, "", false)
	w := do(r, http.MethodGet, "/app/upload", nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "GitHub 账号") ||
		strings.Contains(w.Body.String(), "待配置") {
		t.Fatalf("空库首页应正常渲染账号面板而非引导页: %d", w.Code)
	}

	accForm := url.Values{"name": {"work"}, "token": {"test-token"}, "api_base": {fake.URL}}
	w = do(r, http.MethodPost, "/app/accounts", strings.NewReader(accForm.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "work") || w.Header().Get("HX-Refresh") != "true" {
		t.Fatalf("添加账号异常: %d %s", w.Code, w.Body.String())
	}

	repoForm := url.Values{"url": {"https://github.com/acme/pics"}, "api_base": {fake.URL}}
	w = do(r, http.MethodPost, "/app/repositories", strings.NewReader(repoForm.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "acme/pics") {
		t.Fatalf("登记仓库异常: %d %s", w.Code, w.Body.String())
	}

	w = do(r, http.MethodGet, "/app/navigator", nil, "")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "acme/pics") ||
		!strings.Contains(body, "work") || !strings.Contains(body, "nav-group-count") ||
		strings.Contains(body, "test-token") {
		t.Fatalf("导航面板统计或脱敏异常: %d %s", w.Code, body)
	}

	// 编辑 Token（名称保持不变，账号名禁止修改）
	editForm := url.Values{"id": {"1"}, "name": {"work"}, "token": {""}, "api_base": {fake.URL}}
	w = do(r, http.MethodPost, "/app/accounts/update", strings.NewReader(editForm.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || w.Header().Get("HX-Refresh") != "true" || !strings.Contains(w.Body.String(), "work") {
		t.Fatalf("编辑账号异常: %d %s", w.Code, w.Body.String())
	}
}

func TestWebRepositoryAccountSelection(t *testing.T) {
	r, fake, _ := setupWithSeed(t, "", false)

	// 两个账号：work（先）、acme（后，与仓库 Owner 同名）
	for _, name := range []string{"work", "acme"} {
		form := url.Values{"name": {name}, "token": {"test-token"}, "api_base": {fake.URL}}
		w := do(r, http.MethodPost, "/app/accounts", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
		if w.Code != http.StatusOK {
			t.Fatalf("添加账号 %s 异常: %d", name, w.Code)
		}
	}

	// 登记弹窗不再有账号下拉框或隐藏 account_id，改为按 Owner 自动匹配
	w := do(r, http.MethodGet, "/app/upload", nil, "")
	home := w.Body.String()
	if strings.Contains(home, `id="nav-repo-account"`) || strings.Contains(home, "归属账号") {
		t.Fatal("登记弹窗仍保留账号选择框")
	}
	modalStart := strings.Index(home, `id="nav-repo-form"`)
	modalEnd := strings.Index(home[modalStart:], "</form>")
	modalHTML := home[modalStart : modalStart+modalEnd]
	if strings.Contains(modalHTML, `name="account_id"`) {
		t.Fatal("登记弹窗仍提交 account_id")
	}

	// 不传 account_id：仓库 acme/pics 必须自动落到名为 acme 的账号（第二个）下
	repoForm := url.Values{"url": {"https://github.com/acme/pics"}, "api_base": {fake.URL}}
	w = do(r, http.MethodPost, "/app/repositories", strings.NewReader(repoForm.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "acme/pics") {
		t.Fatalf("登记仓库异常: %d %s", w.Code, w.Body.String())
	}

	// 导航里 acme 组计数为 1，work 组为 0（没有再跑到第一个账号）
	body := do(r, http.MethodGet, "/app/navigator", nil, "").Body.String()
	re := regexp.MustCompile(`nav-group-title"[^>]*>([^<]+)</span>\s*<span class="nav-group-count"[^>]*>(\d+)</span>`)
	counts := map[string]string{}
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		counts[m[1]] = m[2]
	}
	if counts["acme"] != "1" || counts["work"] != "0" {
		t.Fatalf("仓库按 Owner 自动归属错误: %v\n%s", counts, body)
	}
}

func TestWebAccountNameImmutableAndGitkeepHidden(t *testing.T) {
	r, fake := setup(t, "")
	// 注入目录占位文件，验证它不会泄漏到文件列表
	fake.mu.Lock()
	fake.files["blog/.gitkeep"] = []byte("")
	fake.mu.Unlock()

	body := do(r, http.MethodGet, "/app/files"+repoCtx, nil, "").Body.String()
	if strings.Contains(body, ".gitkeep") {
		t.Fatal("文件列表仍暴露 .gitkeep")
	}
	// 进入目录后也不应显示占位文件（但仍能看到目录本身）
	body = do(r, http.MethodGet, "/app/files"+repoCtx+"&path=blog", nil, "").Body.String()
	if strings.Contains(body, ".gitkeep") {
		t.Fatal("目录内仍暴露 .gitkeep")
	}

	// 账号名即 GitHub 用户名，禁止改名
	editForm := url.Values{"id": {"1"}, "name": {"renamed"}, "token": {""}, "api_base": {fake.URL}}
	w := do(r, http.MethodPost, "/app/accounts/update", strings.NewReader(editForm.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "已更新账号") {
		t.Fatalf("账号改名应被拒绝: %d %s", w.Code, w.Body.String())
	}
	body = do(r, http.MethodGet, "/app/navigator", nil, "").Body.String()
	if !strings.Contains(body, "work") || strings.Contains(body, "renamed") {
		t.Fatalf("账号名被篡改: %s", body)
	}
}

func TestWebBatchRepositoryRegistration(t *testing.T) {
	r, _ := setup(t, "")

	// 一次提交多行仓库地址，全部成功
	form := url.Values{
		"urls": {
			"https://github.com/acme/pics2\n" +
				"https://github.com/acme/pics3\n" +
				"\n" + // 空行应被忽略
				"  https://github.com/acme/pics4  ", // 首尾空格应被裁剪
		},
		"api_base": {""},
	}
	w := do(r, http.MethodPost, "/app/repositories", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK {
		t.Fatalf("批量登记异常: %d %s", w.Code, w.Body.String())
	}
	if trigger := w.Header().Get("HX-Trigger"); !strings.Contains(trigger, "select-repo") || !strings.Contains(trigger, "modal-close") {
		t.Fatalf("批量登记成功应关闭弹窗并让 URL 指向首个仓库: %q", trigger)
	}
	body := w.Body.String()
	if !strings.Contains(body, "已登记 3 个仓库") {
		t.Fatalf("缺少批量成功汇总: %s", body)
	}
	for _, name := range []string{"acme/pics2", "acme/pics3", "acme/pics4"} {
		if !strings.Contains(body, name) {
			t.Fatalf("批量登记的 %s 未出现在导航: %s", name, body)
		}
	}

	// 部分失败：重复仓库 + 新仓库，应汇总失败且不整体报错
	form2 := url.Values{
		"urls": {
			"https://github.com/acme/pics2\n" + // 已登记，应失败
				"https://github.com/acme/pics5", // 新仓库，应成功
		},
	}
	w = do(r, http.MethodPost, "/app/repositories", strings.NewReader(form2.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK {
		t.Fatalf("部分失败批量登记异常: %d %s", w.Code, w.Body.String())
	}
	body = w.Body.String()
	if !strings.Contains(body, "1 个失败") || !strings.Contains(body, "acme/pics5") {
		t.Fatalf("部分失败汇总异常: %s", body)
	}

	// 空提交应明确报错
	w = do(r, http.MethodPost, "/app/repositories", strings.NewReader((url.Values{"urls": {"  \n "}}).Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "请至少填写一个仓库地址") {
		t.Fatalf("空提交应报错: %d %s", w.Code, w.Body.String())
	}
}

func TestWebModalErrorsAndNavRefinements(t *testing.T) {
	r, _ := setup(t, "")

	// 新增账号失败：错误应通过 OOB 注入弹窗错误槽，而不是左侧导航
	badAccount := url.Values{"name": {"work"}, "token": {"test-token"}} // 重名
	w := do(r, http.MethodPost, "/app/accounts", strings.NewReader(badAccount.Encode()), "application/x-www-form-urlencoded")
	body := w.Body.String()
	if !strings.Contains(body, `id="account-form-error"`) || !strings.Contains(body, "已存在") {
		t.Fatalf("账号错误未进入弹窗槽: %s", body)
	}
	if strings.Contains(body, `id="navigator-panel"`) && strings.Contains(body, `class="alert alert-error"`) {
		t.Fatal("错误仍渲染在左侧导航面板")
	}

	// 空仓库提交：错误注入 repo-form-error，且不刷新
	w = do(r, http.MethodPost, "/app/repositories", strings.NewReader((url.Values{"urls": {" "}}).Encode()), "application/x-www-form-urlencoded")
	body = w.Body.String()
	if !strings.Contains(body, `id="repo-form-error"`) || !strings.Contains(body, "请至少填写一个仓库地址") {
		t.Fatalf("仓库错误未进入弹窗槽: %s", body)
	}
	if w.Header().Get("HX-Refresh") == "true" {
		t.Fatal("错误时不应整页刷新，否则弹窗错误被冲掉")
	}

	// 导航只显示仓库名（pics），不显示 owner 前缀作为可见文本；title 仍保留全名
	nav := do(r, http.MethodGet, "/app/navigator", nil, "").Body.String()
	if !strings.Contains(nav, `class="nav-leaf-name mono">pics<`) {
		t.Fatalf("导航仓库名未精简: %s", nav)
	}
	if !strings.Contains(nav, `title="acme/pics"`) {
		t.Fatalf("导航 title 应保留完整仓库名: %s", nav)
	}
	if !strings.Contains(nav, "nav-leaf-del") {
		t.Fatal("缺少 hover 显示的删除按钮")
	}

	// 无 URL 仓库参数时没有任何激活/展开项；带上 owner/repo 后仅目标分组展开、目标仓库高亮
	form := url.Values{"urls": {"https://github.com/acme/pics9\nhttps://github.com/acme/pics10"}}
	_ = do(r, http.MethodPost, "/app/repositories", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	nav = do(r, http.MethodGet, "/app/navigator", nil, "").Body.String()
	if strings.Contains(nav, `nav-leaf-row active`) || strings.Contains(nav, "nav-group collapsed") == false {
		t.Fatalf("无 owner/repo 时不应有任何激活项，且所有分组应折叠: %s", nav)
	}
	nav = do(r, http.MethodGet, "/app/navigator?owner=acme&repo=pics9", nil, "").Body.String()
	if !strings.Contains(nav, `nav-leaf-row active`) {
		t.Fatalf("URL 指定仓库后应高亮对应仓库: %s", nav)
	}
	if strings.Contains(nav, "nav-group collapsed") {
		t.Fatalf("URL 指定仓库的分组应展开: %s", nav)
	}
}

func TestWebFilesPagination(t *testing.T) {
	r, fake := setup(t, "")
	for i := 0; i < 75; i++ {
		fake.mu.Lock()
		fake.files[fmt.Sprintf("batch/img_%03d.png", i)] = samplePNG()
		fake.mu.Unlock()
	}
	body := do(r, http.MethodGet, "/app/files"+repoCtx+"&path=batch&page=2", nil, "").Body.String()
	if !strings.Contains(body, `class="pager"`) || !strings.Contains(body, "第 2 / 4 页 · 共 75 项") {
		t.Fatalf("分页控件缺失或页数错误: %s", body[:min(len(body), 800)])
	}
	if n := strings.Count(body, `class="file-card`); n != 20 {
		t.Fatalf("第 2 页应显示 20 个文件卡片，实际 %d 项", n)
	}
	if !strings.Contains(body, `class="btn btn-ghost btn-sm" data-page="1"`) {
		t.Fatal("缺少上一页按钮")
	}
	if !strings.Contains(body, `data-page="3"`) {
		t.Fatal("缺少下一页按钮")
	}
	last := do(r, http.MethodGet, "/app/files"+repoCtx+"&path=batch&page=4", nil, "").Body.String()
	if !strings.Contains(last, "第 4 / 4 页 · 共 75 项") || strings.Count(last, `class="file-card`) != 15 {
		t.Fatal("末页应显示剩余 15 项")
	}
	if !strings.Contains(last, `data-page="5" disabled`) {
		t.Fatal("末页的下一页按钮应禁用")
	}
}

func TestWebDeleteDirectory(t *testing.T) {
	r, fake := setup(t, "")
	fake.mu.Lock()
	fake.files["blog/a.png"] = samplePNG()
	fake.files["blog/sub/b.png"] = samplePNG()
	fake.mu.Unlock()

	before := do(r, http.MethodGet, "/app/files"+repoCtx, nil, "").Body.String()
	if !strings.Contains(before, `data-del-dir="blog"`) || !strings.Contains(before, `hx-post="/app/delete-dir"`) || !strings.Contains(before, ">\n            删除\n          </button>") {
		t.Fatal("目录卡片缺少与文件统一的「删除」按钮")
	}
	form := url.Values{"target": {"blog"}, "path": {""}, "owner": {"acme"}, "repo": {"pics"}}
	w := do(r, http.MethodPost, "/app/delete-dir", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "已删除目录 blog") {
		t.Fatalf("删除目录响应异常: %d %s", w.Code, w.Body.String()[:min(w.Body.Len(), 600)])
	}
	fake.mu.Lock()
	_, a := fake.files["blog/a.png"]
	_, b := fake.files["blog/sub/b.png"]
	fake.mu.Unlock()
	if a || b {
		t.Fatal("目录内文件未被删除")
	}
	if strings.Contains(w.Body.String(), `data-del-dir="blog"`) {
		t.Fatal("删除后目录卡片仍存在")
	}
}

func TestWebViewModeHeader(t *testing.T) {
	r, fake := setup(t, "")
	fake.mu.Lock()
	fake.files["blog/.gitkeep"] = samplePNG()
	fake.files["blog/a.png"] = samplePNG()
	fake.mu.Unlock()

	call := func(mode string) string {
		req := httptest.NewRequest(http.MethodGet, "/app/files"+repoCtx+"&path=blog", nil)
		if mode != "" {
			req.Header.Set("X-View-Mode", mode)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Body.String()
	}
	if body := call("list"); !strings.Contains(body, `id="files-panel" class="panel" data-view="list"`) {
		t.Fatalf("列表模式首帧应直出 data-view=list: %s", body[:min(len(body), 300)])
	}
	if body := call("grid"); !strings.Contains(body, `id="files-panel" class="panel" data-view="grid"`) {
		t.Fatal("缩略图模式首帧应直出 data-view=grid")
	}
	if body := call(""); !strings.Contains(body, `data-view="grid"`) {
		t.Fatal("缺少视图模式请求头时应默认缩略图模式")
	}
}

func TestWebStaleBranchSelfHeals(t *testing.T) {
	r, _, svc := setupWithService(t, "")
	// 模拟登记后远端默认分支由 gh-pages 改为 main，本地记录仍是旧分支
	if err := svc.DB().Model(&imagehub.Repository{}).Where("owner = ? AND name = ?", "acme", "pics").
		Update("branch", "gh-pages").Error; err != nil {
		t.Fatal(err)
	}
	body := do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "").Body.String()
	if !strings.Contains(body, `id="ctx-ref" value="main"`) || strings.Contains(body, "列出文件失败") {
		t.Fatalf("失效分支未自动回退到默认分支: %s", body[:min(len(body), 400)])
	}
	var branch string
	if err := svc.DB().Model(&imagehub.Repository{}).Where("owner = ? AND name = ?", "acme", "pics").
		Pluck("branch", &branch).Error; err != nil || branch != "main" {
		t.Fatalf("本地登记分支未纠正: %q, %v", branch, err)
	}
	// 显式携带旧分支的 htmx 请求也应回退并通过 OOB 修正前端上下文
	files := do(r, http.MethodGet, "/app/files?owner=acme&repo=pics&ref=gh-pages", nil, "").Body.String()
	if strings.Contains(files, "列出文件失败") || !strings.Contains(files, `id="ctx-ref" value="main" hx-swap-oob="outerHTML"`) {
		t.Fatalf("显式旧分支未回退或未同步上下文: %s", files[:min(len(files), 400)])
	}
}

func TestWebViewModeOnlyFromBackendSetting(t *testing.T) {
	r, _ := setup(t, "")
	req := httptest.NewRequest(http.MethodGet, "/app/upload"+repoCtx, nil)
	req.AddCookie(&http.Cookie{Name: "img_hub_view_mode", Value: "list"})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `data-view="grid"`) {
		t.Fatal("旧视图 cookie 不应影响后台账号设置")
	}
	if strings.Contains(w.Header().Get("Set-Cookie"), "img_hub_view_mode") {
		t.Fatal("后端不应再下发视图模式 cookie")
	}
	form := url.Values{"view": {"list"}}
	w = do(r, http.MethodPost, "/app/settings/view", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusNoContent {
		t.Fatalf("保存视图模式失败: %d", w.Code)
	}
	if body := do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "").Body.String(); !strings.Contains(body, `data-view="list"`) {
		t.Fatal("后台账号设置未生效于首帧")
	}
}

func TestWebURLStateRestore(t *testing.T) {
	r, fake := setup(t, "")
	fake.files["blog/sub/.gitkeep"] = samplePNG()
	for i := 0; i < 65; i++ {
		fake.files[fmt.Sprintf("blog/sub/file-%02d.png", i)] = samplePNG()
	}

	w := do(r, http.MethodGet, "/app/upload?owner=acme&repo=pics&path=blog/sub&page=2", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("带状态 URL 打开首页 = %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="ctx-owner" value="acme"`, `id="ctx-repo" value="pics"`,
		`id="ctx-ref" value="main"`, `id="ctx-path" value="blog/sub"`,
		`id="ctx-page" value="2"`, `data-view="grid"`,
		`data-nav-path="blog/sub"`, `data-branch="main"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("URL 状态未还原，缺少 %q", want)
		}
	}
	if !strings.Contains(body, `第 2 / 4 页`) {
		t.Fatal("分页状态未从 URL 还原")
	}
	// 旧链接残留的 ref/view 不参与首页状态，分支走默认分支、视图走账号设置/cookie
	legacy := do(r, http.MethodGet, "/app/upload?owner=acme&repo=pics&ref=dev&view=list", nil, "").Body.String()
	if !strings.Contains(legacy, `id="ctx-ref" value="main"`) || !strings.Contains(legacy, `data-view="grid"`) {
		t.Fatal("首页应忽略旧链接中的 ref/view 参数")
	}
}

func TestWebStatelessURLDrivenNavigation(t *testing.T) {
	r, fake := setup(t, "")
	// 数据库里的激活仓库存在，但无 URL 参数时必须完全无激活、无默认内容
	for _, target := range []string{"/app/upload", "/app/upload?owner=other&repo=missing", "/app/files", "/app/navigator"} {
		body := do(r, http.MethodGet, target, nil, "").Body.String()
		if strings.Contains(body, `nav-leaf-row active`) {
			t.Fatalf("%s 不应出现激活仓库", target)
		}
		if strings.Contains(body, "existing.png") || strings.Contains(body, `data-branch="main"`) {
			t.Fatalf("%s 不应回退到默认仓库内容", target)
		}
		if target != "/app/files" {
			if !strings.Contains(body, "nav-group collapsed") {
				t.Fatalf("%s 所有账号分组应折叠", target)
			}
		}
		if target != "/app/navigator" && !strings.Contains(body, "未选择仓库") {
			t.Fatalf("%s 应展示未选择仓库空态", target)
		}
	}

	// 带 URL 参数时，左侧展开/高亮、文件列表、分支标签全部按 URL 定位
	body := do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "").Body.String()
	for _, want := range []string{`nav-leaf-row active`, `data-branch="main"`, "existing.png", `id="ctx-owner" value="acme"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("URL 指定仓库后缺少 %q", want)
		}
	}
	if strings.Contains(body, "nav-group collapsed") {
		t.Fatal("URL 指定仓库的分组不应折叠")
	}
	// 首页不再把 ref/view 写入地址栏；旧链接中的 ref/view 直接忽略
	body = do(r, http.MethodGet, "/app/upload?owner=acme&repo=pics&ref=dev&view=list", nil, "").Body.String()
	if !strings.Contains(body, `id="ctx-ref" value="main"`) || !strings.Contains(body, `data-view="grid"`) {
		t.Fatal("首页应忽略地址栏中的 ref/view 参数")
	}
	// 分支切换仍通过 #ctx-form 向 htmx 请求传递 ref
	files := do(r, http.MethodGet, "/app/files?owner=acme&repo=pics&ref=dev", nil, "").Body.String()
	if !regexp.MustCompile(`class="branch-tab active"[\s\S]{0,40}data-branch="dev"`).MatchString(files) {
		t.Fatal("htmx 请求中的分支未生效")
	}
	// 左侧导航只在仓库变化时刷新；目录/分支/视图切换不应重建导航 DOM
	nav := do(r, http.MethodGet, "/app/navigator"+repoCtx, nil, "").Body.String()
	if !strings.Contains(nav, `hx-trigger="repo-changed from:body"`) || strings.Contains(nav, `hx-trigger="ctx-changed from:body"`) {
		t.Fatalf("导航刷新触发条件不正确: %s", nav[:min(len(nav), 300)])
	}
	if !strings.Contains(body, `id="files-panel"`) || !strings.Contains(body, `hx-trigger="ctx-changed from:body"`) {
		t.Fatal("文件面板应继续监听 ctx-changed")
	}
	// 无仓库时不执行任何 GitHub 请求（避免误操作数据库默认仓库）
	fake.mu.Lock()
	fake.commits = 0
	fake.mu.Unlock()
	w := do(r, http.MethodPost, "/app/upload", strings.NewReader(""), "application/x-www-form-urlencoded")
	if !strings.Contains(w.Body.String(), "请先从左侧选择一个仓库") {
		t.Fatalf("无仓库上传应被拒绝: %s", w.Body.String())
	}
}

func TestWebInlineDeleteConfirm(t *testing.T) {
	r, fake := setup(t, "")
	fake.mu.Lock()
	fake.files["blog/a.png"] = samplePNG()
	fake.mu.Unlock()

	body := do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "").Body.String()
	if strings.Contains(body, "hx-confirm=") {
		t.Fatal("仍存在原生 hx-confirm 弹窗")
	}
	for _, want := range []string{
		`id="confirm-popover"`, `data-confirm-cancel`, `data-confirm-ok`,
		`data-confirm="确定删除该文件？`, `data-confirm="确定删除目录「blog」？`,
		`data-confirm="删除账号 work`, `hx-trigger="confirm-ok"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("原地确认气泡缺失 %q", want)
		}
	}
	// 未点确认前，点击删除按钮不会直接提交；通过 confirm-ok 事件才真正发起删除
	w := do(r, http.MethodPost, "/app/delete", strings.NewReader((url.Values{
		"target": {"existing.png"}, "owner": {"acme"}, "repo": {"pics"},
	}).Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "已删除 existing.png") {
		t.Fatalf("确认后删除失败: %d", w.Code)
	}
}

func TestWebSettingsModalNesting(t *testing.T) {
	r, _ := setup(t, "")
	body := do(r, http.MethodGet, "/app/upload", nil, "").Body.String()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	classOf := func(n *html.Node) string {
		for _, a := range n.Attr {
			if a.Key == "class" {
				return a.Val
			}
		}
		return ""
	}
	var shell, head *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		c := classOf(n)
		if strings.Contains(c, "settings-shell") {
			shell = n
		}
		if strings.Contains(c, "modal-head") && !strings.Contains(c, "modal-heading") && !strings.Contains(c, "modal-head-actions") {
			head = n
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(doc)
	if shell == nil || head == nil {
		t.Fatal("设置弹窗缺少 settings-shell 或 modal-head")
	}
	if !strings.Contains(classOf(shell.Parent), "settings-card") {
		t.Fatalf("settings-shell 应直接位于 settings-card 下，实际父节点: %q", classOf(shell.Parent))
	}
	if shell.Parent == head {
		t.Fatal("settings-shell 被错误嵌套进 modal-head")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
