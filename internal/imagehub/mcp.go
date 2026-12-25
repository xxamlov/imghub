package imagehub

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	ginmcp "img-hub/internal/ginmcp"
)

const (
	// 上传文件到已登记仓库并返回 CDN 链接
	uploadToolDescription = `Upload a file to a registered repository and return its CDN URL.
Provide base64-encoded file bytes in image_base64 (a data URI prefix is also accepted). Any file type is supported.
Optional filename preserves the original file name; omit it to use a content-derived name.
Optional path places the file in a subdirectory; omit it for the repository root.
Optionally select the target with account_id, repository_id, or owner/repo; otherwise the default repository is used.`

	// 查询仓库基本信息
	getRepoDescription = `Get metadata for a registered repository: default branch, visibility, size, and HTML URL.
Optionally select the repository with account_id, repository_id, or owner/repo; otherwise the default repository is used.`

	// 列出仓库目录内容
	listFilesDescription = `List files and subdirectories in a repository directory, with CDN URLs for files.
Omit path to list the root directory.`

	// 在仓库中创建目录
	createDirectoryDescription = `Create a directory in a repository, for example "blog/2026".
Calling it again for an existing directory has no additional effect.`

	// 删除仓库中的指定文件
	deleteFileDescription = `Delete a file at the given path from a repository.`

	// 根据哈希或路径生成 CDN 链接
	getImageURLDescription = `Build a CDN URL from a SHA-256 hash or a repository file path.
Provide either sha256 or path; when using sha256, ext sets the file extension (default "png").`

	// 列出已登记的图床仓库
	listRepositoriesDescription = `List all registered repositories with their accounts, default branches, and CDN base URLs.`

	// 查询本地上传记录
	listAssetsDescription = `Query upload history with SHA-256 hashes, repository paths, CDN URLs, file sizes, and upload strategies.`
)

// MountMCP 在 Gin 引擎上挂载图床核心 MCP 工具集（账号与仓库管理在 Web 界面完成）。
//
// 使用 ginmcp 的显式工具注册 + 自定义执行函数：不生成额外 HTTP 路由、
// 不走回环 HTTP 调用，也不受默认 10s 客户端超时限制。
func (s *Service) MountMCP(engine *gin.Engine) {
	mcpPath := s.cfg.MCPPath
	engine.Use(func(c *gin.Context) {
		if !strings.HasPrefix(c.Request.URL.Path, mcpPath) {
			c.Next()
			return
		}
		got := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		got = strings.TrimSpace(got)
		if got == "" {
			// 兼容未配置访问令牌的本地单用户场景：默认使用管理员身份
			if s.cfg.AuthToken != "" {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
				return
			}
			if admin, err := s.DefaultAdmin(); err == nil {
				c.Request = c.Request.WithContext(WithUserID(c.Request.Context(), admin.ID))
			}
			c.Next()
			return
		}
		if s.cfg.AuthToken != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.AuthToken)) == 1 {
			if admin, err := s.DefaultAdmin(); err == nil {
				c.Request = c.Request.WithContext(WithUserID(c.Request.Context(), admin.ID))
			}
			c.Next()
			return
		}
		u, err := s.UserByMCPToken(got)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Request = c.Request.WithContext(WithUserID(c.Request.Context(), u.ID))
		c.Next()
	})

	m := ginmcp.New(engine, &ginmcp.Config{
		Name: "imghub",
		// MCP 服务简介
		Description:    "Image hosting tools for uploading files, resolving CDN URLs, and managing registered repositories.",
		ServerVersion:  "2.0.0",
		TransportType:  ginmcp.TransportTypeStreamableHTTP,
		AllowedOrigins: s.cfg.AllowedOrigins,
	})

	m.RegisterTools(
		ginmcp.ToolSpec{OperationID: "upload_image", Description: uploadToolDescription, Method: "POST", Path: "/upload_image", BodyType: UploadImageArgs{}, Tags: []string{"image", "upload"}},
		ginmcp.ToolSpec{OperationID: "get_image_url", Description: getImageURLDescription, Method: "POST", Path: "/get_image_url", BodyType: GetImageURLArgs{}, Tags: []string{"image", "read"}},
		ginmcp.ToolSpec{OperationID: "list_assets", Description: listAssetsDescription, Method: "POST", Path: "/list_assets", BodyType: ListAssetsArgs{}, Tags: []string{"local", "read"}},
		ginmcp.ToolSpec{OperationID: "list_files", Description: listFilesDescription, Method: "POST", Path: "/list_files", BodyType: ListFilesArgs{}, Tags: []string{"repo", "read"}},
		ginmcp.ToolSpec{OperationID: "create_directory", Description: createDirectoryDescription, Method: "POST", Path: "/create_directory", BodyType: CreateDirectoryArgs{}, Tags: []string{"repo", "write"}},
		ginmcp.ToolSpec{OperationID: "delete_file", Description: deleteFileDescription, Method: "POST", Path: "/delete_file", BodyType: DeleteFileArgs{}, Tags: []string{"repo", "write"}},
		ginmcp.ToolSpec{OperationID: "get_repo", Description: getRepoDescription, Method: "POST", Path: "/get_repo", BodyType: GetRepoArgs{}, Tags: []string{"repo", "read"}},
		ginmcp.ToolSpec{OperationID: "list_repositories", Description: listRepositoriesDescription, Method: "POST", Path: "/list_repositories", BodyType: map[string]interface{}{}, Tags: []string{"local", "read"}},
	)

	m.SetExecuteToolFunc(func(ctx context.Context, operationID string, parameters map[string]interface{}) (interface{}, error) {
		switch operationID {
		case "upload_image":
			args, err := decodeToolArgs[UploadImageArgs](parameters)
			if err != nil {
				return nil, err
			}
			return s.UploadImage(ctx, args)
		case "get_image_url":
			args, err := decodeToolArgs[GetImageURLArgs](parameters)
			if err != nil {
				return nil, err
			}
			return s.GetImageURL(ctx, args)
		case "list_assets":
			args, err := decodeToolArgs[ListAssetsArgs](parameters)
			if err != nil {
				return nil, err
			}
			return s.ListAssets(ctx, args)
		case "list_files":
			args, err := decodeToolArgs[ListFilesArgs](parameters)
			if err != nil {
				return nil, err
			}
			return s.ListFiles(ctx, args)
		case "create_directory":
			args, err := decodeToolArgs[CreateDirectoryArgs](parameters)
			if err != nil {
				return nil, err
			}
			return s.CreateDirectory(ctx, args)
		case "delete_file":
			args, err := decodeToolArgs[DeleteFileArgs](parameters)
			if err != nil {
				return nil, err
			}
			return s.DeleteFile(ctx, args)
		case "get_repo":
			args, err := decodeToolArgs[GetRepoArgs](parameters)
			if err != nil {
				return nil, err
			}
			return s.GetRepo(ctx, args)
		case "list_repositories":
			return s.ListRepositories(ctx)
		default:
			return nil, fmt.Errorf("unknown tool: %s", operationID)
		}
	})

	m.Mount(s.cfg.MCPPath)
}

func decodeToolArgs[T any](parameters map[string]interface{}) (T, error) {
	var args T
	raw, err := json.Marshal(parameters)
	if err != nil {
		return args, fmt.Errorf("invalid tool arguments: %w", err)
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, fmt.Errorf("invalid tool arguments: %w", err)
	}
	return args, nil
}
