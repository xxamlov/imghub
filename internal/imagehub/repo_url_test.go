package imagehub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseRepoURL(t *testing.T) {
	cases := []struct {
		in                  string
		owner, name, branch string
		wantErr             bool
	}{
		{"https://github.com/acme/pics", "acme", "pics", "", false},
		{"https://github.com/acme/pics/", "acme", "pics", "", false},
		{"https://github.com/acme/pics.git", "acme", "pics", "", false},
		{"https://www.github.com/acme/pics/tree/develop", "acme", "pics", "develop", false},
		{"http://github.com/acme/pics", "acme", "pics", "", false},
		{"git@github.com:acme/pics.git", "acme", "pics", "", false},
		{"ssh://git@github.com/acme/pics.git", "acme", "pics", "", false},
		{"acme/pics", "acme", "pics", "", false},
		{"https://cdn.jsdelivr.net/gh/acme/pics@release", "acme", "pics", "release", false},
		{"", "", "", "", true},
		{"https://github.com/acme", "", "", "", true},
		{"https://gitlab.com/acme/pics", "", "", "", true},
		{"https://github.com/acme/bad repo", "", "", "", true},
		{"https://github.com/acme/pics/tree/bad..branch", "", "", "", true},
	}
	for _, tc := range cases {
		owner, name, branch, err := ParseRepoURL(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseRepoURL(%q) 应返回错误，实际 %s/%s@%s", tc.in, owner, name, branch)
			}
			continue
		}
		if err != nil || owner != tc.owner || name != tc.name || branch != tc.branch {
			t.Errorf("ParseRepoURL(%q) = (%q,%q,%q,%v)，期望 (%q,%q,%q)", tc.in, owner, name, branch, err, tc.owner, tc.name, tc.branch)
		}
	}
}

func TestCreateRepositoryURLAndDefaultBranch(t *testing.T) {
	mock := newMockGitHub()
	mock.defaultBranches["bob/gallery"] = "trunk"
	srv := httptest.NewServer(mock.handler(t))
	defer srv.Close()

	svc, err := NewService(testServiceConfig(t))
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

	// 只传 URL，自动读取远端默认分支
	repo, err := svc.CreateRepository(ctx, CreateRepositoryArgs{
		URL: "https://github.com/bob/gallery",
	})
	if err != nil || repo.Branch != "trunk" || repo.FullName != "bob/gallery" {
		t.Fatalf("URL 登记异常: %+v err=%v", repo, err)
	}
	if repo.CDNBase != "https://cdn.jsdelivr.net/gh/bob/gallery@trunk" {
		t.Fatalf("CDN 基址异常: %s", repo.CDNBase)
	}

	// 显式分支优先于默认分支探测
	repo2, err := svc.CreateRepository(ctx, CreateRepositoryArgs{
		URL: "https://github.com/acme/other/tree/dev",
	})
	if err != nil || repo2.Branch != "dev" {
		t.Fatalf("URL 分支解析异常: %+v err=%v", repo2, err)
	}

	// 探测失败时给出明确错误而非静默回退 main
	broken := httptest.NewServer(http.NotFoundHandler())
	defer broken.Close()
	acc2, err := svc.CreateAccount(ctx, CreateAccountArgs{
		Name: "broken", Token: "test-token", APIBase: broken.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateRepository(ctx, CreateRepositoryArgs{
		AccountID: acc2.ID, URL: "https://github.com/acme/missing",
	})
	if err == nil || !strings.Contains(err.Error(), "默认分支失败") {
		t.Fatalf("探测失败应返回明确错误: %v", err)
	}
}
