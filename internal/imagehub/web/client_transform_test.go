package web_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"img-hub/internal/imagehub"
)

func clientTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: uint8(x * 2), B: uint8(y * 3), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func clientTestWebP() []byte {
	return append([]byte("RIFF\x1a\x00\x00\x00WEBP"), []byte("client-thumb")...)
}

type clientUploadOptions struct {
	clientFlag bool
	thumb      []byte
}

func postClientUpload(t *testing.T, r *gin.Engine, name string, main []byte, opt clientUploadOptions) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("files", name)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(main)
	if opt.clientFlag {
		mw.WriteField("client_transform", "1")
	}
	if opt.thumb != nil {
		tw, err := mw.CreateFormFile("client_thumb_0", "thumb.webp")
		if err != nil {
			t.Fatal(err)
		}
		tw.Write(opt.thumb)
	}
	mw.WriteField("owner", "acme")
	mw.WriteField("repo", "pics")
	mw.Close()
	return do(r, http.MethodPost, "/app/upload", &buf, mw.FormDataContentType()).Result()
}

// TestWebClientTransformSetting 验证前端格式处理开关保存、权限与页面状态展示
func TestWebClientTransformSetting(t *testing.T) {
	r, _, svc := setupWithService(t, "")
	if svc.ClientTransform() {
		t.Fatal("前端格式处理默认应关闭")
	}
	w := do(r, http.MethodPost, "/app/settings/client-transform", strings.NewReader("enabled=1"), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `client-transform-status-tag`) || !strings.Contains(w.Body.String(), "已开启") {
		t.Fatalf("开启前端格式处理失败: %d %s", w.Code, w.Body.String())
	}
	if !svc.ClientTransform() {
		t.Fatal("开关未持久化")
	}
	body := do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "").Body.String()
	if !strings.Contains(body, `data-cfg-client-transform="true"`) || !strings.Contains(body, `id="client-transform-switch"`) {
		t.Fatal("工作台未透出前端格式处理开关状态")
	}
	if !strings.Contains(body, "开启前端格式处理") {
		t.Fatal("缺少中文开关文案")
	}
	en := do(r, http.MethodGet, "/app/upload"+repoCtx+"&lang=en", nil, "").Body.String()
	if !strings.Contains(en, "Enable client-side format processing") || !strings.Contains(en, "When enabled, Web uploads are converted") {
		t.Fatal("英文界面缺少对应翻译")
	}
	w = do(r, http.MethodPost, "/app/settings/client-transform", nil, "application/x-www-form-urlencoded")
	if svc.ClientTransform() || !strings.Contains(w.Body.String(), "未开启") {
		t.Fatalf("关闭前端格式处理失败: %s", w.Body.String())
	}
}

// TestWebClientTransformUploadSkipsServer 验证前端处理上传跳过服务端转换并保留缩略图
func TestWebClientTransformUploadSkipsServer(t *testing.T) {
	r, fake, svc := setupWithService(t, "")
	ctx := imagehub.WithUserID(context.Background(), 1)
	if err := svc.SetTransformConfig(ctx, imagehub.TransformConfig{
		ConvertFormat: "webp", ThumbEnabled: true, ThumbMaxWidth: 64, ThumbMaxHeight: 64, ThumbFit: "contain",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetClientTransform(true); err != nil {
		t.Fatal(err)
	}
	pngData := clientTestPNG(t)
	thumb := clientTestWebP()

	// 前端已处理：主文件保持 PNG 原字节（服务端未做 WebP 转换），缩略图按前端上传的 WebP 落库
	resp := postClientUpload(t, r, "photo.png", pngData, clientUploadOptions{clientFlag: true, thumb: thumb})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("前端处理上传失败: %d", resp.StatusCode)
	}
	fake.mu.Lock()
	main, hasMain := fake.files["photo.png"]
	gotThumb, hasThumb := fake.files["photo_thumb.webp"]
	fake.mu.Unlock()
	if !hasMain || !bytes.Equal(main, pngData) {
		t.Fatalf("服务端不应重复转换主文件: hasMain=%v", hasMain)
	}
	if !hasThumb || !bytes.Equal(gotThumb, thumb) {
		t.Fatalf("前端缩略图未落库: hasThumb=%v", hasThumb)
	}

	// 前端未标记时，服务端仍按原逻辑做转换与缩略图
	resp = postClientUpload(t, r, "server.png", pngData, clientUploadOptions{})
	resp.Body.Close()
	fake.mu.Lock()
	_, serverMain := fake.files["server.webp"]
	_, serverThumb := fake.files["server_thumb.webp"]
	fake.mu.Unlock()
	if !serverMain || !serverThumb {
		t.Fatal("未标记前端处理的上传应回退服务端转换")
	}
}

// TestWebClientTransformRejectsInvalidThumb 验证非法缩略图被忽略，主文件仍正常上传
func TestWebClientTransformRejectsInvalidThumb(t *testing.T) {
	r, fake, svc := setupWithService(t, "")
	if err := svc.SetClientTransform(true); err != nil {
		t.Fatal(err)
	}
	resp := postClientUpload(t, r, "bad.png", clientTestPNG(t), clientUploadOptions{
		clientFlag: true, thumb: []byte("not-a-webp"),
	})
	resp.Body.Close()
	fake.mu.Lock()
	_, hasMain := fake.files["bad.png"]
	_, hasThumb := fake.files["bad_thumb.webp"]
	fake.mu.Unlock()
	if !hasMain || hasThumb {
		t.Fatalf("非法缩略图应被忽略: main=%v thumb=%v", hasMain, hasThumb)
	}
}

// TestWebClientTransformSettingRequiresAdmin 验证非管理员不可修改前端处理开关
func TestWebClientTransformSettingRequiresAdmin(t *testing.T) {
	r, _, svc := setupWithService(t, "")
	if err := svc.SetAccountMode(nil, true); err != nil {
		t.Fatal(err)
	}
	// 普通用户创建并登录
	if _, err := svc.CreateSystemUser(imagehub.CreateUserArgs{
		Username: "alice@example.com", Password: "pass123456", IsAdmin: false,
	}); err != nil {
		t.Fatal(err)
	}
	aliceForm := url.Values{"username": {"alice@example.com"}, "password": {"pass123456"}}
	aliceLogin := do(r, http.MethodPost, "/app/login", strings.NewReader(aliceForm.Encode()), "application/x-www-form-urlencoded")
	var aliceCookie string
	for _, c := range aliceLogin.Result().Cookies() {
		if c.Name == "img_hub_session" {
			aliceCookie = c.Value
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/app/settings/client-transform", strings.NewReader("enabled=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "img_hub_session", Value: aliceCookie})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if svc.ClientTransform() {
		t.Fatal("非管理员不应成功开启前端格式处理")
	}
}

// TestWebClientTransformJS 验证前端按需 CDN 加载与 Canvas 处理逻辑存在且无重复声明
func TestWebClientTransformJS(t *testing.T) {
	b, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for _, want := range []string{
		"loadCDNLibrary", "cdn.jsdelivr.net/npm/heic2any", "unpkg.com/heic2any",
		"decodeBrowserImage", "videoFirstFrameCanvas", "resizeThumbnailCanvas",
		"encodeThumbnailWebP", "client_transform", "client_thumb_", "requestSubmit()",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("app.js 缺少前端格式处理实现 %q", want)
		}
	}
	if strings.Contains(js, "canvasToBlob(thumbCanvas, 'image/webp', 0.82)") {
		t.Fatal("缩略图应使用体积自适应编码而非固定 0.82 质量")
	}
	if !strings.Contains(js, "blob.size < file.size") {
		t.Fatal("缩略图体积不应超过原图")
	}
	if strings.Count(js, "const fileInput = $('file-input');") != 1 {
		t.Fatal("fileInput 不应重复声明")
	}
}
