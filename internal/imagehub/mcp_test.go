package imagehub

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"

	"github.com/gin-gonic/gin"
)

func mcpPost(t *testing.T, url, token, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestMCPUploadImageEndToEnd(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mock := newMockGitHub()
	ghSrv := httptest.NewServer(mock.handler(t))
	defer ghSrv.Close()

	cfg := testServiceConfig(t)
	cfg.AuthToken = "mcp-secret"
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	seedCtx := WithUserID(context.Background(), 1)
	if _, err := svc.CreateAccount(seedCtx, CreateAccountArgs{
		Name: "work", Token: "test-token", APIBase: ghSrv.URL,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateRepository(seedCtx, CreateRepositoryArgs{
		URL: "https://github.com/acme/pics",
	}); err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	svc.MountMCP(r)
	srv := httptest.NewServer(r)
	defer srv.Close()

	// 无鉴权必须被拒绝
	resp := mcpPost(t, srv.URL+"/mcp", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("期望 401，实际 %d", resp.StatusCode)
	}

	// tools/list 仅暴露图床核心 8 个工具，账号与仓库管理在 Web 界面完成
	resp = mcpPost(t, srv.URL+"/mcp", "mcp-secret", `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	var list struct {
		Result struct {
			Tools []struct {
				Name        string                 `json:"name"`
				InputSchema map[string]interface{} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	wantTools := []string{
		"upload_image", "get_image_url", "list_assets", "list_files", "create_directory", "delete_file", "get_repo", "list_repositories",
	}
	if len(list.Result.Tools) != len(wantTools) {
		t.Fatalf("工具数量异常: %d", len(list.Result.Tools))
	}
	for i, name := range wantTools {
		if list.Result.Tools[i].Name != name {
			t.Fatalf("工具名异常: got %s, want %s", list.Result.Tools[i].Name, name)
		}
	}
	props := list.Result.Tools[0].InputSchema["properties"].(map[string]interface{})
	if _, ok := props["image_base64"]; !ok {
		t.Fatalf("缺少 image_base64 参数: %v", props)
	}
	if _, ok := props["proxy"]; !ok {
		t.Fatalf("缺少 proxy 参数: %v", props)
	}

	// tools/call 上传图片
	callBody, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name": "upload_image",
			"arguments": map[string]interface{}{
				"image_base64": base64.StdEncoding.EncodeToString(samplePNG()),
			},
		},
	})
	resp = mcpPost(t, srv.URL+"/mcp", "mcp-secret", string(callBody))
	var call struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error interface{} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&call); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if call.Error != nil {
		t.Fatalf("tools/call 返回错误: %v", call.Error)
	}
	if len(call.Result.Content) != 1 || call.Result.Content[0].Type != "text" {
		t.Fatalf("返回内容异常: %+v", call.Result.Content)
	}
	var result UploadResult
	if err := json.Unmarshal([]byte(call.Result.Content[0].Text), &result); err != nil {
		t.Fatalf("解析工具结果失败: %v", err)
	}
	if result.Strategy != "contents" || result.URL != "https://cdn.jsdelivr.net/gh/acme/pics@main/"+result.SHA256+".png" {
		t.Fatalf("上传结果异常: %+v", result)
	}

	// 仓库管理工具：create_repo 默认 auto_init=true
	createBody, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]interface{}{
			"name":      "get_repo",
			"arguments": map[string]interface{}{"owner": "acme", "repo": "pics"},
		},
	})
	resp = mcpPost(t, srv.URL+"/mcp", "mcp-secret", string(createBody))
	var createResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error interface{} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&createResp); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if createResp.Error != nil || !strings.Contains(createResp.Result.Content[0].Text, "main") {
		t.Fatalf("get_repo 异常: %+v", createResp)
	}

	// 本地链接工具：get_image_url
	urlBody, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0", "id": 5, "method": "tools/call",
		"params": map[string]interface{}{
			"name":      "get_image_url",
			"arguments": map[string]interface{}{"sha256": result.SHA256, "ext": "png"},
		},
	})
	resp = mcpPost(t, srv.URL+"/mcp", "mcp-secret", string(urlBody))
	var urlResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error interface{} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&urlResp); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if urlResp.Error != nil || !strings.Contains(urlResp.Result.Content[0].Text, result.URL) {
		t.Fatalf("get_image_url 异常: %+v", urlResp)
	}

	// 任意非图片内容现在按 .bin 上传，不再被拒绝
	otherBody := bytes.Replace(callBody, []byte(base64.StdEncoding.EncodeToString(samplePNG())), []byte("aGVsbG8="), 1)
	resp = mcpPost(t, srv.URL+"/mcp", "mcp-secret", string(otherBody))
	var other struct {
		Result map[string]interface{} `json:"result"`
		Error  interface{}            `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&other); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if other.Error != nil || !strings.Contains(fmt.Sprint(other.Result), ".bin") {
		t.Fatalf("非图片文件应成功上传为 .bin: %+v", other)
	}

	// 空内容仍应返回 MCP 错误而非崩溃
	badBody := bytes.Replace(callBody, []byte(base64.StdEncoding.EncodeToString(samplePNG())), []byte(""), 1)
	resp = mcpPost(t, srv.URL+"/mcp", "mcp-secret", string(badBody))
	var bad struct {
		Result map[string]interface{} `json:"result"`
		Error  interface{}            `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&bad); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if bad.Error == nil {
		t.Fatalf("空内容应返回 JSON-RPC 错误: %+v", bad)
	}
}

// TestMCPMultiAccountEndToEnd 验证多账号/多仓库登记后 MCP 核心工具按默认账号上传与查询。
func TestMCPMultiAccountEndToEnd(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mock := newMockGitHub()
	ghSrv := httptest.NewServer(mock.handler(t))
	defer ghSrv.Close()

	cfg := testServiceConfig(t)
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	admin, err := svc.DefaultAdmin()
	if err != nil {
		t.Fatal(err)
	}
	seedCtx := WithUserID(context.Background(), admin.ID)
	r := gin.New()
	svc.MountMCP(r)
	srv := httptest.NewServer(r)
	defer srv.Close()

	call := func(name string, args map[string]interface{}) string {
		t.Helper()
		body, _ := json.Marshal(map[string]interface{}{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]interface{}{"name": name, "arguments": args},
		})
		resp := mcpPost(t, srv.URL+"/mcp", "", string(body))
		defer resp.Body.Close()
		var out struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			} `json:"result"`
			Error map[string]interface{} `json:"error"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if out.Error != nil || out.Result.IsError || len(out.Result.Content) == 0 {
			t.Fatalf("MCP %s 失败: %+v", name, out)
		}
		return out.Result.Content[0].Text
	}

	// 账号与仓库登记在 Web 界面完成，这里直接通过 Service 准备数据
	if _, err := svc.CreateAccount(seedCtx, CreateAccountArgs{
		Name: "personal", Token: "test-token", APIBase: ghSrv.URL,
	}); err != nil {
		t.Fatal(err)
	}
	repo, err := svc.CreateRepository(seedCtx, CreateRepositoryArgs{
		URL: "https://github.com/bob/gallery", Activate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if repo.FullName != "bob/gallery" {
		t.Fatalf("创建仓库异常: %s", repo.FullName)
	}
	txt := call("upload_image", map[string]interface{}{
		"image_base64": base64.StdEncoding.EncodeToString(samplePNG()),
	})
	if !strings.Contains(txt, "/gh/bob/gallery@main/") || strings.Contains(txt, "/assets/") {
		t.Fatalf("默认上传未落到新仓库: %s", txt)
	}
	txt = call("list_repositories", map[string]interface{}{})
	if !strings.Contains(txt, `"is_active":true`) || !strings.Contains(txt, `"account_name":"personal"`) {
		t.Fatalf("list_repositories 返回异常: %s", txt)
	}
	txt = call("list_assets", map[string]interface{}{})
	if !strings.Contains(txt, `"strategy":"contents"`) {
		t.Fatalf("list_assets 返回异常: %s", txt)
	}
}

// TestMCPDescriptionsAreEnglishOnly 验证 MCP 暴露给模型的描述为简洁英文，不夹带中文或内部实现细节
func TestMCPDescriptionsAreEnglishOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := testServiceConfig(t)
	cfg.AuthToken = "mcp-secret"
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	r := gin.New()
	svc.MountMCP(r)
	srv := httptest.NewServer(r)
	defer srv.Close()

	hasHan := func(s string) bool {
		for _, r := range s {
			if unicode.Is(unicode.Han, r) {
				return true
			}
		}
		return false
	}
	check := func(label, s string) {
		t.Helper()
		if hasHan(s) {
			t.Fatalf("%s 含中文: %s", label, s)
		}
		for _, noise := range []string{"SQLite", "jsDelivr", "Contents API", ".gitkeep", "IMG_HUB_MAX_BYTES", "magic bytes"} {
			if strings.Contains(s, noise) {
				t.Fatalf("%s 不应包含内部实现细节 %q: %s", label, noise, s)
			}
		}
	}

	initResp := mcpPost(t, srv.URL+"/mcp", "mcp-secret", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	var init struct {
		Result struct {
			Instructions string `json:"instructions"`
		} `json:"result"`
	}
	if err := json.NewDecoder(initResp.Body).Decode(&init); err != nil {
		t.Fatal(err)
	}
	initResp.Body.Close()
	check("MCP instructions", init.Result.Instructions)

	listResp := mcpPost(t, srv.URL+"/mcp", "mcp-secret", `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	var list struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				InputSchema struct {
					Properties map[string]struct {
						Description string `json:"description"`
					} `json:"properties"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(listResp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	listResp.Body.Close()
	if len(list.Result.Tools) != 8 {
		t.Fatalf("期望 8 个工具，实际 %d", len(list.Result.Tools))
	}
	for _, tool := range list.Result.Tools {
		check(tool.Name+" description", tool.Description)
		for name, prop := range tool.InputSchema.Properties {
			check(tool.Name+"."+name, prop.Description)
		}
	}
}
