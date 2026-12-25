package imagehub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockGitHub struct {
	mu                   sync.Mutex
	files                map[string]string
	requests             []string
	contentsTooLarge     bool
	contentsConflictOnce bool
	conflictOnce         bool
	conflicted           bool
	head                 string
	patchCount           int
	deletedTreePaths     []string
	createdRepo          string
	deletedPath          string
	defaultBranches      map[string]string
}

func newMockGitHub() *mockGitHub {
	return &mockGitHub{files: map[string]string{}, head: "head-1", defaultBranches: map[string]string{}}
}

func (m *mockGitHub) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization 错误: %q", got)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.requests = append(m.requests, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/user/repos":
			fmt.Fprint(w, `[{"full_name":"acme/pics","default_branch":"main","private":false,"size":12,"html_url":"https://github.com/acme/pics","description":"图床"}]`)
			return

		case r.Method == http.MethodPost && (r.URL.Path == "/user/repos" || strings.HasSuffix(r.URL.Path, "/repos")):
			var body struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Private     bool   `json:"private"`
				AutoInit    bool   `json:"auto_init"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.createdRepo = body.Name
			owner := "acme"
			if strings.HasPrefix(r.URL.Path, "/orgs/") {
				owner = strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/orgs/"), "/repos")
			}
			fmt.Fprintf(w, `{"full_name":%q,"default_branch":"main","private":%t,"size":0,"html_url":"https://github.com/%s/%s","description":%q}`,
				owner+"/"+body.Name, body.Private, owner, body.Name, body.Description)
			return

		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/pics":
			fmt.Fprint(w, `{"full_name":"acme/pics","default_branch":"main","private":false,"size":12,"html_url":"https://github.com/acme/pics"}`)
			return
		}

		const reposPrefix = "/repos/"
		if !strings.HasPrefix(r.URL.Path, reposPrefix) {
			http.NotFound(w, r)
			return
		}
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, reposPrefix), "/", 3)
		if len(parts) < 2 {
			http.NotFound(w, r)
			return
		}
		rest := "/"
		if len(parts) == 3 {
			rest += parts[2]
		}

		switch {
		case r.Method == http.MethodGet && (rest == "" || rest == "/"):
			full := parts[0] + "/" + parts[1]
			branch := "main"
			if b, ok := m.defaultBranches[full]; ok {
				branch = b
			}
			fmt.Fprintf(w, `{"full_name":%q,"default_branch":%q,"private":false,"size":12,"html_url":"https://github.com/%s"}`,
				full, branch, full)
			return

		case r.Method == http.MethodGet && (rest == "/contents" || strings.HasPrefix(rest, "/contents/")):
			dir := strings.Trim(strings.TrimPrefix(rest, "/contents"), "/")
			if dir != "" {
				if sha, ok := m.files[dir]; ok {
					fmt.Fprintf(w, `{"sha":%q}`, sha)
					return
				}
				if strings.Contains(r.Header.Get("Accept"), "object+json") {
					w.WriteHeader(http.StatusNotFound)
					fmt.Fprint(w, `{"message":"Not Found"}`)
					return
				}
			}
			out := []map[string]interface{}{}
			for path, sha := range m.files {
				if dir == "" {
					idx := strings.LastIndex(path, "/")
					name := path
					if idx >= 0 {
						name = path[idx+1:]
					}
					out = append(out, map[string]interface{}{
						"name": name, "path": path, "sha": sha, "size": 10, "type": "file",
					})
					continue
				}
				if strings.HasPrefix(path, dir+"/") {
					rel := strings.TrimPrefix(path, dir+"/")
					if !strings.Contains(rel, "/") {
						out = append(out, map[string]interface{}{
							"name": rel, "path": path, "sha": sha, "size": 10, "type": "file",
						})
					}
				}
			}
			_ = json.NewEncoder(w).Encode(out)

		case r.Method == http.MethodDelete && strings.HasPrefix(rest, "/contents/"):
			path := strings.TrimPrefix(rest, "/contents/")
			var body struct {
				SHA string `json:"sha"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if sha, ok := m.files[path]; !ok || sha != body.SHA {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"message":"sha does not match"}`)
				return
			}
			delete(m.files, path)
			m.deletedPath = path
			fmt.Fprint(w, `{"commit":{"sha":"delete-commit"}}`)

		case r.Method == http.MethodPut && strings.HasPrefix(rest, "/contents/"):
			if m.contentsTooLarge {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"message":"The requested blob is too large to fetch via the API","errors":[{"resource":"Blob","code":"too_large"}]}`)
				return
			}
			path := strings.TrimPrefix(rest, "/contents/")
			var body struct {
				Content string `json:"content"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("PUT body: %v", err)
			}
			data, err := base64.StdEncoding.DecodeString(body.Content)
			if err != nil {
				t.Errorf("PUT content: %v", err)
			}
			m.files[path] = gitBlobSHA(data)
			if m.contentsConflictOnce && !m.conflicted {
				m.conflicted = true
				w.WriteHeader(http.StatusUnprocessableEntity)
				fmt.Fprint(w, `{"message":"Invalid request.\n\n\"sha\" wasn't supplied."}`)
				return
			}
			fmt.Fprint(w, `{"commit":{"sha":"contents-commit"}}`)

		case r.Method == http.MethodPost && rest == "/git/blobs":
			var body struct {
				Content  string `json:"content"`
				Encoding string `json:"encoding"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			data, err := base64.StdEncoding.DecodeString(body.Content)
			if err != nil || body.Encoding != "base64" {
				t.Errorf("git blob body 异常: %v enc=%s", err, body.Encoding)
			}
			fmt.Fprintf(w, `{"sha":%q}`, gitBlobSHA(data))

		case r.Method == http.MethodGet && rest == "/git/ref/heads/main":
			fmt.Fprintf(w, `{"object":{"sha":%q}}`, m.head)

		case r.Method == http.MethodGet && strings.HasPrefix(rest, "/git/commits/"):
			fmt.Fprint(w, `{"tree":{"sha":"base-tree"}}`)

		case r.Method == http.MethodGet && strings.HasPrefix(rest, "/git/trees/"):
			entries := []map[string]string{{"path": "README.md", "type": "blob"}}
			dirs := map[string]bool{}
			for p := range m.files {
				entries = append(entries, map[string]string{"path": p, "type": "blob"})
				if i := strings.Index(p, "/"); i >= 0 {
					dirs[p[:i]] = true
				}
			}
			for d := range dirs {
				entries = append(entries, map[string]string{"path": d, "type": "tree"})
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"tree": entries, "truncated": false})

		case r.Method == http.MethodPost && rest == "/git/trees":
			var body struct {
				Tree []struct {
					Path string      `json:"path"`
					SHA  interface{} `json:"sha"`
				} `json:"tree"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, e := range body.Tree {
				if e.SHA == nil {
					m.deletedTreePaths = append(m.deletedTreePaths, e.Path)
				}
			}
			fmt.Fprint(w, `{"sha":"new-tree"}`)

		case r.Method == http.MethodPost && rest == "/git/commits":
			fmt.Fprint(w, `{"sha":"git-commit"}`)

		case r.Method == http.MethodPatch && rest == "/git/refs/heads/main":
			m.patchCount++
			if m.conflictOnce && !m.conflicted {
				m.conflicted = true
				m.head = "head-2"
				w.WriteHeader(http.StatusUnprocessableEntity)
				fmt.Fprint(w, `{"message":"Update is not a fast forward"}`)
				return
			}
			fmt.Fprint(w, `{"ref":"refs/heads/main","object":{"sha":"git-commit"}}`)

		default:
			t.Errorf("未预期的请求: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func testConfig(t *testing.T, mock *mockGitHub, threshold int64) AccountConfig {
	t.Helper()
	return AccountConfig{
		Token:            "test-token",
		APIBase:          "https://api.github.com",
		GitDataThreshold: threshold,
		JSDelivrBase:     "https://cdn.jsdelivr.net",
		HTTPTimeout:      5 * time.Second,
	}
}

func testServiceConfig(t *testing.T) Config {
	t.Helper()
	return Config{
		DBPath:           t.TempDir() + "/test.db",
		MaxBytes:         1 << 20,
		GitDataThreshold: GitHubObjectGetMaxBytes,
		JSDelivrBase:     "https://cdn.jsdelivr.net",
		HTTPTimeout:      5 * time.Second,
	}
}

func TestUploadContentsAndDedupe(t *testing.T) {
	mock := newMockGitHub()
	srv := httptest.NewServer(mock.handler(t))
	defer srv.Close()

	cfg := testConfig(t, mock, GitHubObjectGetMaxBytes)
	cfg.APIBase = srv.URL
	gh := NewGitHubClient(cfg)
	img, err := DecodeImage(base64.StdEncoding.EncodeToString(samplePNG()), 1<<20)
	if err != nil {
		t.Fatal(err)
	}

	first, err := gh.Upload(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, img, "images")
	if err != nil {
		t.Fatalf("首次上传失败: %v", err)
	}
	if first.Strategy != "contents" || first.Cached || first.Commit != "contents-commit" {
		t.Fatalf("首次上传结果异常: %+v", first)
	}
	wantURL := "https://cdn.jsdelivr.net/gh/acme/pics@main/images/" + img.SHA256 + ".png"
	if first.URL != wantURL {
		t.Fatalf("URL 不匹配: got %s, want %s", first.URL, wantURL)
	}
	if first.ImmutableURL != "https://cdn.jsdelivr.net/gh/acme/pics@contents-commit/images/"+img.SHA256+".png" {
		t.Fatalf("不可变 URL 不匹配: %s", first.ImmutableURL)
	}

	before := len(mock.requests)
	second, err := gh.Upload(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, img, "images")
	if err != nil {
		t.Fatalf("重复上传失败: %v", err)
	}
	if !second.Cached || second.Strategy != "dedupe" || second.URL != first.URL {
		t.Fatalf("去重结果异常: %+v", second)
	}
	if len(mock.requests)-before != 1 {
		t.Fatalf("去重应只发 1 次 GET，实际 %d 次: %v", len(mock.requests)-before, mock.requests[before:])
	}
}

func TestUploadOriginalFilename(t *testing.T) {
	mock := newMockGitHub()
	srv := httptest.NewServer(mock.handler(t))
	defer srv.Close()

	cfg := testConfig(t, mock, GitHubObjectGetMaxBytes)
	cfg.APIBase = srv.URL
	gh := NewGitHubClient(cfg)
	img, err := DecodeImage(base64.StdEncoding.EncodeToString(samplePNG()), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	img.Name = "我的图片 (1).PNG"

	first, err := gh.Upload(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, img, "images")
	if err != nil {
		t.Fatalf("原名上传失败: %v", err)
	}
	want := "https://cdn.jsdelivr.net/gh/acme/pics@main/images/" + url.PathEscape("我的图片 (1)") + ".png"
	if first.URL != want {
		t.Fatalf("原名 URL 不匹配: got %s, want %s", first.URL, want)
	}
	if first.Cached || first.Strategy != "contents" {
		t.Fatalf("首次上传结果异常: %+v", first)
	}

	// 同名同内容应命中去重
	second, err := gh.Upload(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, img, "images")
	if err != nil || !second.Cached || second.Strategy != "dedupe" || second.URL != first.URL {
		t.Fatalf("同名同内容应去重: res=%+v err=%v", second, err)
	}

	// 同名不同内容应覆盖原路径；主链接改为 commit 固定版本，避免 CDN 缓存旧内容
	other, err := DecodeImage(base64.StdEncoding.EncodeToString(samplePNG2()), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	other.Name = img.Name
	third, err := gh.Upload(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, other, "images")
	if err != nil || third.Cached || !third.Overwritten || third.Path != first.Path ||
		third.BranchURL != first.URL || third.URL != third.ImmutableURL || third.URL == first.URL {
		t.Fatalf("同名不同内容应覆盖并返回新 commit 链接: res=%+v err=%v", third, err)
	}
}

func TestUploadGitData(t *testing.T) {
	mock := newMockGitHub()
	srv := httptest.NewServer(mock.handler(t))
	defer srv.Close()

	cfg := testConfig(t, mock, 1) // 强制走 Git Data API
	cfg.APIBase = srv.URL
	gh := NewGitHubClient(cfg)
	img, err := DecodeImage(base64.StdEncoding.EncodeToString(samplePNG()), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	res, err := gh.Upload(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, img, "blog/2026")
	if err != nil {
		t.Fatalf("Git Data 上传失败: %v", err)
	}
	if res.Strategy != "git-data" || res.Commit != "git-commit" {
		t.Fatalf("结果异常: %+v", res)
	}
	if !strings.Contains(res.URL, "/gh/acme/pics@main/blog/2026/"+img.SHA256+".png") {
		t.Fatalf("URL 异常: %s", res.URL)
	}
	want := []string{
		"GET /repos/acme/pics/contents/blog/2026/" + img.SHA256 + ".png",
		"POST /repos/acme/pics/git/blobs",
		"GET /repos/acme/pics/git/ref/heads/main",
		"GET /repos/acme/pics/git/commits/head-1",
		"POST /repos/acme/pics/git/trees",
		"POST /repos/acme/pics/git/commits",
		"PATCH /repos/acme/pics/git/refs/heads/main",
	}
	if strings.Join(mock.requests, "|") != strings.Join(want, "|") {
		t.Fatalf("请求序列不符:\n got=%v\nwant=%v", mock.requests, want)
	}
}

func TestUploadContentsTooLargeFallback(t *testing.T) {
	mock := newMockGitHub()
	mock.contentsTooLarge = true
	srv := httptest.NewServer(mock.handler(t))
	defer srv.Close()

	cfg := testConfig(t, mock, GitHubObjectGetMaxBytes)
	cfg.APIBase = srv.URL
	gh := NewGitHubClient(cfg)
	img, _ := DecodeImage(base64.StdEncoding.EncodeToString(samplePNG()), 1<<20)

	res, err := gh.Upload(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, img, "images")
	if err != nil {
		t.Fatalf("降级失败: %v", err)
	}
	if res.Strategy != "git-data" || res.Commit != "git-commit" {
		t.Fatalf("降级结果异常: %+v", res)
	}
}

func TestUploadContentsConcurrentConflictDedupe(t *testing.T) {
	mock := newMockGitHub()
	mock.contentsConflictOnce = true
	srv := httptest.NewServer(mock.handler(t))
	defer srv.Close()

	cfg := testConfig(t, mock, GitHubObjectGetMaxBytes)
	cfg.APIBase = srv.URL
	gh := NewGitHubClient(cfg)
	img, _ := DecodeImage(base64.StdEncoding.EncodeToString(samplePNG()), 1<<20)

	res, err := gh.Upload(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, img, "images")
	if err != nil {
		t.Fatalf("并发冲突处理失败: %v", err)
	}
	if !res.Cached || res.Strategy != "dedupe" {
		t.Fatalf("期望去重命中，实际 %+v", res)
	}
}

func TestUploadGitDataRefConflictRetry(t *testing.T) {
	mock := newMockGitHub()
	mock.conflictOnce = true
	srv := httptest.NewServer(mock.handler(t))
	defer srv.Close()

	cfg := testConfig(t, mock, 1)
	cfg.APIBase = srv.URL
	gh := NewGitHubClient(cfg)
	img, _ := DecodeImage(base64.StdEncoding.EncodeToString(samplePNG()), 1<<20)

	res, err := gh.Upload(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, img, "images")
	if err != nil {
		t.Fatalf("冲突重试失败: %v", err)
	}
	if mock.patchCount != 2 || res.Commit != "git-commit" {
		t.Fatalf("冲突重试次数异常: patch=%d commit=%s", mock.patchCount, res.Commit)
	}
}

type flakyRoundTripper struct {
	calls int
	err   error
}

func (f *flakyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls++
	if f.calls == 1 {
		return nil, f.err
	}
	return http.DefaultTransport.RoundTrip(req)
}

func TestDoJSONRetriesTransientEOF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"message":"Not Found"}`)
	}))
	defer srv.Close()

	ft := &flakyRoundTripper{err: io.ErrUnexpectedEOF}
	gh := &GitHubClient{cfg: AccountConfig{Token: "test-token"}, client: &http.Client{Transport: ft}}
	var out map[string]interface{}
	status, err := gh.doJSON(context.Background(), RepoRef{}, http.MethodGet, srv.URL, nil, "application/vnd.github+json", &out)
	if err != nil {
		t.Fatalf("瞬时 EOF 应自动重试: %v", err)
	}
	if status != http.StatusOK || ft.calls != 2 || out["message"] != "Not Found" {
		t.Fatalf("重试结果异常: status=%d calls=%d out=%v", status, ft.calls, out)
	}
}

func TestDoJSONDoesNotRetryPost(t *testing.T) {
	ft := &flakyRoundTripper{err: io.ErrUnexpectedEOF}
	gh := &GitHubClient{cfg: AccountConfig{Token: "test-token"}, client: &http.Client{Transport: ft}}
	_, err := gh.doJSON(context.Background(), RepoRef{}, http.MethodPost, "https://api.github.com/test", nil, "application/vnd.github+json", nil)
	if err == nil || ft.calls != 1 {
		t.Fatalf("非幂等请求不应重试: err=%v calls=%d", err, ft.calls)
	}
}

func TestDeleteDirectory(t *testing.T) {
	mock := newMockGitHub()
	mock.files["blog/2026/a.png"] = "sha-a"
	mock.files["blog/b.jpg"] = "sha-b"
	srv := httptest.NewServer(mock.handler(t))
	defer srv.Close()

	cfg := testConfig(t, mock, GitHubObjectGetMaxBytes)
	cfg.APIBase = srv.URL
	gh := NewGitHubClient(cfg)

	res, err := gh.DeleteDirectory(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, "blog", "")
	if err != nil {
		t.Fatalf("删除目录失败: %v", err)
	}
	if !res.Deleted || res.Path != "blog" || res.Commit != "git-commit" {
		t.Fatalf("删除目录结果异常: %+v", res)
	}
	if len(mock.deletedTreePaths) != 1 || mock.deletedTreePaths[0] != "blog" {
		t.Fatalf("应通过单次 git tree 删除目录 blog，实际: %v", mock.deletedTreePaths)
	}
	if mock.patchCount != 1 {
		t.Fatalf("应更新一次分支 ref，实际 %d", mock.patchCount)
	}
	if _, err := gh.DeleteDirectory(context.Background(), RepoRef{Owner: "acme", Repo: "pics", Branch: "main"}, "not-exist", ""); err == nil {
		t.Fatal("删除不存在的目录应报错")
	}
}
