package web_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"img-hub/internal/imagehub"
)

func TestWebHistoryPageFiltersAndIsolation(t *testing.T) {
	r, _, svc := setupWithService(t, "")
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	adminUser, err := svc.DefaultAdmin()
	if err != nil {
		t.Fatal(err)
	}
	doWithCookie(r, http.MethodPost, "/app/settings/account-mode", "enabled=on", "application/x-www-form-urlencoded", admin)

	// 未登录访问历史页应跳转到登录页
	if w := do(r, http.MethodGet, "/app/history", nil, ""); w.Code != http.StatusFound || w.Header().Get("Location") != "/app/login" {
		t.Fatalf("未登录访问 /app/history 异常: %d %s", w.Code, w.Header().Get("Location"))
	}
	plain, err := svc.CreateSystemUser(imagehub.CreateUserArgs{Username: "plain", Password: "plain-pass-123"})
	if err != nil {
		t.Fatal(err)
	}
	plainCookie := loginAs(t, r, "plain", "plain-pass-123")

	db := svc.DB()
	for i := 0; i < 25; i++ {
		a := imagehub.Activity{
			UserID: adminUser.ID, Kind: "upload", Filename: fmt.Sprintf("admin_%02d.png", i),
			Repository: "jetiny/imghub_asset", Path: fmt.Sprintf("dir%d", i%3),
			Status: "success", URL: fmt.Sprintf("https://cdn.jsdelivr.net/gh/jetiny/imghub_asset@main/admin_%02d.png", i),
		}
		if i%5 == 0 {
			a.Status = "failed"
			a.Detail = "upload rejected"
		}
		if err := db.Create(&a).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range []imagehub.Activity{
		{UserID: adminUser.ID, Kind: "convert", Filename: "clip.mp4", Repository: "jetiny/imghub_asset",
			Status: "success", ConvertFormat: "WEBP", ThumbEnabled: true, ThumbSize: 256, Detail: "video first frame"},
		{UserID: plain.ID, Kind: "upload", Filename: "plain_secret.png", Repository: "jetiny/imghub_asset",
			Status: "success", URL: "https://cdn.jsdelivr.net/gh/jetiny/imghub_asset@main/plain_secret.png"},
	} {
		if err := db.Create(&a).Error; err != nil {
			t.Fatal(err)
		}
	}

	get := func(target string, cookies ...*http.Cookie) string {
		w := doWithCookie(r, http.MethodGet, target, "", "", cookies...)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", target, w.Code)
		}
		return w.Body.String()
	}

	// 默认全部：25 上传 + 1 转换 = 26 条，第一页 20 条；不泄露其他账号记录
	all := get("/app/history", admin)
	if !strings.Contains(all, "共 26 条记录") || strings.Contains(all, "plain_secret.png") {
		t.Fatal("历史页总数或账号隔离异常")
	}
	if !strings.Contains(all, `href="/app/history"`) || !strings.Contains(all, "/app/history?kind=upload") {
		t.Fatal("历史页缺少入口或筛选标签")
	}

	// 分页：第 2 页 6 条
	page2 := get("/app/history?page=2", admin)
	if !strings.Contains(page2, "第 2 / 2 页 · 共 26 条记录") {
		t.Fatal("历史页分页异常")
	}

	// 类型筛选
	converts := get("/app/history?kind=convert", admin)
	if !strings.Contains(converts, "共 1 条记录") || !strings.Contains(converts, "clip.mp4") {
		t.Fatal("转换记录筛选异常")
	}
	uploads := get("/app/history?kind=upload", admin)
	if !strings.Contains(uploads, "共 25 条记录") || strings.Contains(uploads, "clip.mp4") {
		t.Fatal("上传记录筛选异常")
	}

	// 状态筛选
	failed := get("/app/history?status=failed", admin)
	if !strings.Contains(failed, "共 5 条记录") || !strings.Contains(failed, "upload rejected") {
		t.Fatal("失败状态筛选异常")
	}

	// 关键词搜索
	kw := get("/app/history?q=" + url.QueryEscape("admin_07"), admin)
	if !strings.Contains(kw, "共 1 条记录") || !strings.Contains(kw, "admin_07.png") {
		t.Fatal("关键词搜索异常")
	}

	// 普通用户仅能查看自己的历史
	plainPage := get("/app/history", plainCookie)
	if !strings.Contains(plainPage, "共 1 条记录") || !strings.Contains(plainPage, "plain_secret.png") || strings.Contains(plainPage, "admin_00.png") {
		t.Fatal("普通用户历史记录隔离异常")
	}

	// 英文渲染与语言切换保留当前路径
	lang := do(r, http.MethodGet, "/app/lang?lang=en&next="+url.QueryEscape("/app/history"), nil, "")
	if lang.Code != http.StatusFound {
		t.Fatalf("语言切换异常: %d", lang.Code)
	}
	en := get("/app/history", admin, lang.Result().Cookies()[0])
	if !strings.Contains(en, `<html lang="en"`) || !strings.Contains(en, ">History<") || !strings.Contains(en, ">Search<") {
		t.Fatal("英文历史页渲染异常")
	}

	// 弹窗片段接口仍可用
	frag := get("/app/activity?kind=convert&page=1", admin)
	if !strings.Contains(frag, "clip.mp4") {
		t.Fatal("弹窗记录接口异常")
	}
}
