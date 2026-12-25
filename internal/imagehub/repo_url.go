package imagehub

import (
	"fmt"
	"net/url"
	"strings"
)

// ParseRepoURL 从 GitHub 仓库地址解析 owner/repo 与可选分支。
// 支持以下写法：
//   - https://github.com/owner/repo （可带 .git、末尾 /、www.）
//   - https://github.com/owner/repo/tree/branch
//   - git@github.com:owner/repo.git / ssh://git@github.com/owner/repo.git
//   - owner/repo
//   - https://cdn.jsdelivr.net/gh/owner/repo[@branch]
func ParseRepoURL(raw string) (owner, name, branch string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", "", fmt.Errorf("仓库地址不能为空")
	}
	raw = strings.TrimRight(raw, "/")

	// 处理 SCP 风格 SSH 地址：git@github.com:owner/repo.git
	if strings.HasPrefix(raw, "git@github.com:") {
		raw = "https://github.com/" + strings.TrimPrefix(raw, "git@github.com:")
	} else if !strings.Contains(raw, "://") {
		raw = "https://github.com/" + raw
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", "", "", fmt.Errorf("仓库地址格式非法: %w", err)
	}
	host := strings.ToLower(u.Hostname())
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")

	switch host {
	case "github.com", "www.github.com":
		if len(segments) < 2 || segments[0] == "" || segments[1] == "" {
			return "", "", "", fmt.Errorf("仓库地址需包含 owner/repo，例如 https://github.com/owner/repo")
		}
		owner, name = segments[0], strings.TrimSuffix(segments[1], ".git")
		if len(segments) >= 4 && (segments[2] == "tree" || segments[2] == "blob") {
			branch = segments[3]
		}
	case "cdn.jsdelivr.net":
		if len(segments) < 3 || segments[0] != "gh" {
			return "", "", "", fmt.Errorf("jsDelivr 地址需形如 https://cdn.jsdelivr.net/gh/owner/repo")
		}
		owner = segments[1]
		repoPart := segments[2]
		if at := strings.IndexByte(repoPart, '@'); at > 0 {
			branch = repoPart[at+1:]
			repoPart = repoPart[:at]
		}
		name = strings.TrimSuffix(repoPart, ".git")
	default:
		return "", "", "", fmt.Errorf("仅支持 github.com 仓库地址，实际域名为 %q", host)
	}

	if err := validateRepoName(owner); err != nil {
		return "", "", "", fmt.Errorf("Owner 非法: %w", err)
	}
	if err := validateRepoName(name); err != nil {
		return "", "", "", err
	}
	if branch != "" {
		if strings.ContainsAny(branch, " \t\r\n\\?#") || strings.Contains(branch, "..") {
			return "", "", "", fmt.Errorf("地址中的分支名非法: %q", branch)
		}
	}
	return owner, name, branch, nil
}
