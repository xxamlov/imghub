package imagehub

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func newTestService(t *testing.T, mock *mockGitHub) (*Service, func()) {
	t.Helper()
	srv := httptest.NewServer(mock.handler(t))
	cfg := testServiceConfig(t)
	cfg.JSDelivrBase = "https://cdn.jsdelivr.net"
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()
	if _, err := svc.CreateAccount(ctx, CreateAccountArgs{
		Name: "work", Token: "test-token", APIBase: srv.URL,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateRepository(ctx, CreateRepositoryArgs{
		URL: "https://github.com/acme/pics",
	}); err != nil {
		t.Fatal(err)
	}
	return svc, srv.Close
}

func TestRepoManagementTools(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mock := newMockGitHub()
	svc, closeSrv := newTestService(t, mock)
	defer closeSrv()
	ctx := context.Background()

	repos, err := svc.ListRepos(ctx, ListReposArgs{PerPage: 10})
	if err != nil || len(repos) != 1 || repos[0].FullName != "acme/pics" {
		t.Fatalf("ListRepos 异常: repos=%+v err=%v", repos, err)
	}

	created, err := svc.CreateRepo(ctx, CreateRepoArgs{
		Name: "new-pics", Description: "test", Private: false, AutoInit: true,
	})
	if err != nil || mock.createdRepo != "new-pics" || created.CDNBase != "https://cdn.jsdelivr.net/gh/acme/new-pics@main" {
		t.Fatalf("CreateRepo 异常: %+v err=%v createdRepo=%s", created, err, mock.createdRepo)
	}
	if created.RepositoryID == 0 {
		t.Fatal("CreateRepo 未自动登记到本地仓库表")
	}

	info, err := svc.GetRepo(ctx, GetRepoArgs{})
	if err != nil || info.DefaultBranch != "main" {
		t.Fatalf("GetRepo 异常: %+v err=%v", info, err)
	}

	up, err := svc.UploadImage(ctx, UploadImageArgs{ImageBase64: base64.StdEncoding.EncodeToString(samplePNG())})
	if err != nil {
		t.Fatalf("UploadImage 异常: %v", err)
	}

	files, err := svc.ListFiles(ctx, ListFilesArgs{})
	if err != nil || len(files) != 1 || files[0].Path != up.Path || files[0].CDNURL != up.URL {
		t.Fatalf("ListFiles 异常: %+v err=%v", files, err)
	}

	// 跨仓库上传：先登记 other 仓库，再按 owner/repo 覆盖
	if _, err := svc.CreateRepository(ctx, CreateRepositoryArgs{Owner: "acme", Name: "other", Branch: "dev"}); err != nil {
		t.Fatal(err)
	}
	upOther, err := svc.UploadImage(ctx, UploadImageArgs{
		ImageBase64: base64.StdEncoding.EncodeToString(samplePNG()),
		Owner:       "acme", Repo: "other", Branch: "dev",
	})
	if err != nil || upOther.URL != "https://cdn.jsdelivr.net/gh/acme/other@dev/"+upOther.SHA256+".png" {
		t.Fatalf("跨仓库上传异常: %+v err=%v", upOther, err)
	}

	// URL 登记 + 默认分支自动探测
	mock.defaultBranches["bob/auto-branch"] = "develop"
	autoRepo, err := svc.CreateRepository(ctx, CreateRepositoryArgs{
		URL: "https://github.com/bob/auto-branch",
	})
	if err != nil || autoRepo.Branch != "develop" || autoRepo.FullName != "bob/auto-branch" {
		t.Fatalf("URL 登记与默认分支探测异常: %+v err=%v", autoRepo, err)
	}

	// 本地链接推导（当前激活仓库仍是 acme/pics）
	urlRes, err := svc.GetImageURL(ctx, GetImageURLArgs{SHA256: up.SHA256, Ext: "png"})
	if err != nil || urlRes.URL != up.URL {
		t.Fatalf("GetImageURL 异常: %+v err=%v", urlRes, err)
	}
	urlByPath, err := svc.GetImageURL(ctx, GetImageURLArgs{Path: up.Path})
	if err != nil || urlByPath.URL != up.URL {
		t.Fatalf("GetImageURL(path) 异常: %+v err=%v", urlByPath, err)
	}

	deleted, err := svc.DeleteFile(ctx, DeleteFileArgs{Path: up.Path})
	if err != nil || !deleted.Deleted || mock.deletedPath != up.Path {
		t.Fatalf("DeleteFile 异常: %+v err=%v", deleted, err)
	}
	files, err = svc.ListFiles(ctx, ListFilesArgs{})
	if err != nil || len(files) != 0 {
		t.Fatalf("删除后文件仍在: %+v err=%v", files, err)
	}

	// 本地上传索引
	assets, err := svc.ListAssets(ctx, ListAssetsArgs{AccountID: 1})
	if err != nil || len(assets) != 1 || assets[0].Path != upOther.Path {
		t.Fatalf("ListAssets 异常: %+v err=%v", assets, err)
	}
}

func TestMultiAccountAndRepositorySwitch(t *testing.T) {
	mock := newMockGitHub()
	srv := httptest.NewServer(mock.handler(t))
	defer srv.Close()
	cfg := testServiceConfig(t)
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()

	acc1, err := svc.CreateAccount(ctx, CreateAccountArgs{
		Name: "work", Token: "test-token", APIBase: srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	acc2, err := svc.CreateAccount(ctx, CreateAccountArgs{
		Name: "personal", Token: "test-token", APIBase: srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Token 不出现在视图 JSON 中
	if !acc1.HasToken {
		t.Fatalf("账号视图应标记 HasToken: %+v", acc1)
	}
	rawAcc, _ := json.Marshal(acc1)
	if strings.Contains(string(rawAcc), "test-token") {
		t.Fatalf("账号视图泄露 Token: %s", rawAcc)
	}
	accounts, err := svc.ListAccounts(ctx)
	if err != nil || len(accounts) != 2 || accounts[1].Name != "personal" {
		t.Fatalf("ListAccounts 异常: %+v err=%v", accounts, err)
	}

	repo1, err := svc.CreateRepository(ctx, CreateRepositoryArgs{
		AccountID: acc1.ID, URL: "https://github.com/acme/pics",
	})
	if err != nil {
		t.Fatal(err)
	}
	mock.defaultBranches["bob/gallery"] = "trunk"
	repo2, err := svc.CreateRepository(ctx, CreateRepositoryArgs{
		AccountID: acc2.ID, URL: "https://github.com/bob/gallery.git",
	})
	if err != nil {
		t.Fatal(err)
	}
	if repo2.Branch != "trunk" {
		t.Fatalf("未读取远端默认分支 trunk: %+v", repo2)
	}
	if !repo1.IsActive || repo2.IsActive {
		t.Fatalf("首个仓库应自动激活: %+v / %+v", repo1, repo2)
	}

	// 按 repository_id 上传到第二个账号的仓库
	up, err := svc.UploadImage(ctx, UploadImageArgs{
		ImageBase64:  base64.StdEncoding.EncodeToString(samplePNG()),
		RepositoryID: repo2.ID,
	})
	if err != nil || up.URL != "https://cdn.jsdelivr.net/gh/bob/gallery@trunk/"+up.SHA256+".png" {
		t.Fatalf("指定仓库上传失败: %+v err=%v", up, err)
	}
	if up.Path != up.SHA256+".png" {
		t.Fatalf("图片应直接落在仓库根目录: %s", up.Path)
	}

	// 切换激活仓库后，默认上传应落到 bob/gallery
	if err := svc.SetActiveRepository(ctx, repo2.ID); err != nil {
		t.Fatal(err)
	}
	active, err := svc.ActiveRepository(ctx)
	if err != nil || active.ID != repo2.ID || active.AccountName != "personal" {
		t.Fatalf("切换激活仓库失败: %+v err=%v", active, err)
	}
	up2, err := svc.UploadImage(ctx, UploadImageArgs{
		ImageBase64: base64.StdEncoding.EncodeToString(samplePNG()),
	})
	if err != nil || up2.URL != up.URL {
		t.Fatalf("切换后默认上传异常: %+v err=%v", up2, err)
	}

	assets, err := svc.ListAssets(ctx, ListAssetsArgs{})
	if err != nil || len(assets) != 1 || assets[0].RepositoryID != repo2.ID {
		t.Fatalf("上传索引异常: %+v err=%v", assets, err)
	}

	// 删除账号应级联清理其仓库与资产，并自动切换激活仓库
	if err := svc.DeleteAccount(ctx, acc2.ID); err != nil {
		t.Fatal(err)
	}
	accounts, _ = svc.ListAccounts(ctx)
	repos, _ := svc.ListRepositories(ctx)
	assets, _ = svc.ListAssets(ctx, ListAssetsArgs{})
	if len(accounts) != 1 || len(repos) != 1 || len(assets) != 0 {
		t.Fatalf("级联删除异常: accounts=%d repos=%d assets=%d", len(accounts), len(repos), len(assets))
	}
	active, err = svc.ActiveRepository(ctx)
	if err != nil || active.ID != repo1.ID {
		t.Fatalf("删除激活账号后未切换仓库: %+v err=%v", active, err)
	}
}
