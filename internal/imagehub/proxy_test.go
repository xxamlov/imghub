package imagehub

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestParseProxy(t *testing.T) {
	cases := []struct {
		raw, user, pass, want string
		wantErr               bool
	}{
		{"http://127.0.0.1:7890", "", "", "http://127.0.0.1:7890", false},
		{"https://proxy.example.com:8443", "", "", "https://proxy.example.com:8443", false},
		{"socks5://127.0.0.1:1080", "", "", "socks5://127.0.0.1:1080", false},
		{"socks5h://127.0.0.1:1080", "", "", "socks5://127.0.0.1:1080", false},
		{"http://127.0.0.1:7890", "alice", "secret", "http://alice:secret@127.0.0.1:7890", false},
		{"ftp://127.0.0.1:21", "", "", "", true},
		{"http://", "", "", "", true},
		{"://bad", "", "", "", true},
	}
	for _, tc := range cases {
		u, err := ParseProxy(tc.raw, tc.user, tc.pass)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ParseProxy(%q) err=%v wantErr=%v", tc.raw, err, tc.wantErr)
		}
		if err == nil && u.String() != tc.want {
			t.Fatalf("ParseProxy(%q) = %s, want %s", tc.raw, u.String(), tc.want)
		}
	}
}

// recordingProxy 是一个最小 HTTP 正向代理，记录收到的请求并转发给目标。
type recordingProxy struct {
	mu       sync.Mutex
	requests []string
}

func (p *recordingProxy) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() {
			t.Errorf("代理收到非绝对 URI: %s", r.URL.String())
		}
		p.mu.Lock()
		p.requests = append(p.requests, r.Method+" "+r.URL.String())
		p.mu.Unlock()

		outReq := r.Clone(r.Context())
		outReq.RequestURI = ""
		outReq.URL.Scheme = "http"
		outReq.URL.Host = r.URL.Host
		resp, err := http.DefaultTransport.RoundTrip(outReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = copyBody(w, resp.Body)
	}
}

func copyBody(w http.ResponseWriter, r interface{ Read([]byte) (int, error) }) (int64, error) {
	buf := make([]byte, 32<<10)
	var total int64
	for {
		n, err := r.Read(buf)
		if n > 0 {
			written, werr := w.Write(buf[:n])
			total += int64(written)
			if werr != nil {
				return total, werr
			}
		}
		if err != nil {
			return total, nil
		}
	}
}

func TestProxyOverridePerToolCall(t *testing.T) {
	mock := newMockGitHub()
	ghSrv := httptest.NewServer(mock.handler(t))
	defer ghSrv.Close()

	proxy := &recordingProxy{}
	proxySrv := httptest.NewServer(proxy.handler(t))
	defer proxySrv.Close()

	cfg := testServiceConfig(t)
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if _, err := svc.CreateAccount(context.Background(), CreateAccountArgs{
		Name: "work", Token: "test-token", APIBase: ghSrv.URL,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateRepository(context.Background(), CreateRepositoryArgs{
		Owner: "acme", Name: "pics",
	}); err != nil {
		t.Fatal(err)
	}

	// 通过工具级 proxy 参数上传，请求应经过代理
	res, err := svc.UploadImage(context.Background(), UploadImageArgs{
		ImageBase64: base64.StdEncoding.EncodeToString(samplePNG()),
		Proxy:       proxySrv.URL,
	})
	if err != nil {
		t.Fatalf("经代理上传失败: %v", err)
	}
	if res.Strategy != "contents" {
		t.Fatalf("上传策略异常: %+v", res)
	}
	proxy.mu.Lock()
	got := len(proxy.requests)
	proxy.mu.Unlock()
	if got < 2 {
		t.Fatalf("代理未转发足够请求: %d %v", got, proxy.requests)
	}

	// 无效代理 scheme 应明确报错
	_, err = svc.ListRepos(context.Background(), ListReposArgs{Proxy: "ftp://127.0.0.1:21"})
	if err == nil || !strings.Contains(err.Error(), "代理配置错误") {
		t.Fatalf("非法代理应报错，实际: %v", err)
	}
}

func TestGlobalProxyConfig(t *testing.T) {
	mock := newMockGitHub()
	ghSrv := httptest.NewServer(mock.handler(t))
	defer ghSrv.Close()

	proxy := &recordingProxy{}
	proxySrv := httptest.NewServer(proxy.handler(t))
	defer proxySrv.Close()

	cfg := testServiceConfig(t)
	cfg.ProxyURL = proxySrv.URL
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if _, err := svc.CreateAccount(context.Background(), CreateAccountArgs{
		Name: "work", Token: "test-token", APIBase: ghSrv.URL,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateRepository(context.Background(), CreateRepositoryArgs{
		Owner: "acme", Name: "pics",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ListRepos(context.Background(), ListReposArgs{}); err != nil {
		t.Fatalf("全局代理请求失败: %v", err)
	}
	proxy.mu.Lock()
	got := len(proxy.requests)
	proxy.mu.Unlock()
	if got == 0 {
		t.Fatal("全局代理未生效")
	}
	// 确保代理地址可被安全摘要（不泄露凭据）
	parsed, _ := url.Parse(proxySrv.URL)
	if ProxySummary("http://user:pass@"+parsed.Host) != "http://"+parsed.Host {
		t.Fatal("ProxySummary 泄露了凭据")
	}

	// 关闭代理总开关后，即使全局与工具级都指定了代理，也必须直连
	if err := svc.SetProxyEnabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	proxy.mu.Lock()
	before := len(proxy.requests)
	proxy.mu.Unlock()
	if _, err := svc.ListRepos(context.Background(), ListReposArgs{Proxy: proxySrv.URL}); err != nil {
		t.Fatalf("停用代理后直连请求失败: %v", err)
	}
	proxy.mu.Lock()
	after := len(proxy.requests)
	proxy.mu.Unlock()
	if after != before {
		t.Fatalf("代理总开关已关闭，但仍转发了 %d 次请求", after-before)
	}
}
