# img-hub 项目长期约定

## 开发/测试工作流（用户明确要求，2026-12-22）

- **每次修改代码后，立即执行 `cd /d/repo/img-hub/cmd/img-hub && go run .` 启动服务**，方便用户直接测试；不要只做编译/测试就停下等用户自己启动。
- 若服务已在运行，修改前先停掉旧进程再重新 `go run .`，避免端口占用与旧代码残留。
- 启动后确认 `/healthz`、`/`、`/mcp` 可用，并把可访问地址告知用户。

## 架构要点

- Gin + `html/template` + 本地嵌入 htmx 2.0.4；MCP Streamable HTTP `/mcp`（17 工具）。
- GORM + `github.com/glebarez/sqlite`（纯 Go，适配 CGO_ENABLED=0），默认 `data/img-hub.db`；账号/Token/仓库/上传索引全部落 SQLite，`.env` 只放服务级可选参数。
- 图片内容寻址 `<sha256>.<ext>` 直接写仓库根目录，Contents API（≤1MB）与 Git Data API 双通道，jsDelivr 分发。
- 仓库登记只需粘贴 GitHub URL，分支优先级：显式 branch > URL 分支 > GitHub 默认分支；本地不需要 clone。
