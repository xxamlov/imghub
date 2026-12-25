# 红茶图床工具箱（img-hub）

简体中文 | [English](README.en.md)

基于 Go / Gin 与嵌入版 `ginmcp` 构建的自托管图床与仓库管理工具：以 GitHub 仓库作为存储后端、jsDelivr 作为 CDN，同时提供 Web 工作台与 MCP 服务。无需预置 `GITHUB_TOKEN` 即可启动，GitHub 账号、Token 与仓库全部在 Web 界面按系统账号隔离登记。

## 功能介绍

- **多 GitHub 账号与仓库**：支持登记多个 PAT 与仓库，按系统账号隔离配置与上传索引；左侧树形导航切换仓库、创建 / 删除目录、删除文件与目录、分页浏览。
- **开箱即用**：不依赖 `GITHUB_TOKEN` 启动，默认管理员 `admin` / `imghub.redtea.top`，进入 `/app` 后填写 PAT 与仓库地址即可使用。
- **任意格式上传与处理**：支持任意文件类型；可配置自动格式转换、WebP 缩略图（图片）与视频首帧缩略图（需系统安装 `ffmpeg`），上传与转换历史可查。
- **CDN 与缓存**：默认 jsDelivr CDN，支持自定义 CDN 基址；使用 commit 固定链接降低 `@main` 缓存带来的同名覆盖问题。
- **网络与代理**：支持全局兜底代理、账号级代理与单次请求代理覆盖，支持 `http` / `https` / `socks5` / `socks5h`。
- **Web 工作台**：URL 驱动状态、列表 / 网格双视图、上传进度、目录删除、独立历史页（上传记录 / 转换记录 / 活动记录）、中英文切换、深浅主题（Cookie 持久化）。
- **系统账号与邮箱闭环**：管理员可开关邮箱注册与验证码登录，配置 oqumail 兼容邮件接口；邮箱验证码自动注册并仅发送一封邮件，首次登录强制设置密码；密码登录支持账号或邮箱；系统账号支持关键字搜索。
- **MCP 服务**：内置 Streamable HTTP `/mcp`（协议 `2025-03-26`），Bearer Token 映射到系统账号，暴露 8 个核心工具，供 Cursor / Claude Desktop / Cline 等客户端直接调用。
- **收录与匿名统计**：提供 `robots.txt`、`sitemap.xml`、canonical / Open Graph / Twitter Card 分享卡片与 JSON-LD；自建第一方匿名埋点（不采集 IP / 邮箱 / 文件名 / 令牌），管理员可在 `/app/analytics` 查看 PV/UV、来源归因、语言分布与转化漏斗。

## 快速开始

环境要求：Go 1.23+；如需视频首帧缩略图，另需安装 `ffmpeg` 并加入 `PATH`。

```bash
git clone <your-repo-url> img-hub
cd img-hub
cp .env.example .env      # 可选，全部参数均有默认值
CGO_ENABLED=0 go run ./cmd/img-hub
```

启动后访问：

- 首页（免登录）：<http://127.0.0.1:8080/>
- 工作台（需登录）：<http://127.0.0.1:8080/app>
- 健康检查：<http://127.0.0.1:8080/healthz>
- MCP 端点：<http://127.0.0.1:8080/mcp>

首次登录使用默认管理员账号 `admin`、密码 `imghub.redtea.top`，登录后请及时修改密码。

### 首次使用流程

1. 进入 `/app/upload`，点击左侧「+ 账号」，填写 GitHub PAT 与账号名称（操作指南见弹窗内图示）。
2. 点击「+ 仓库」，粘贴 `https://github.com/<owner>/<repo>` 完成登记。
3. 在上传区拖入或选择文件，上传完成后即可复制主图 / 缩略图 CDN 链接。
4. 点击顶部「MCP 接入」查看当前账号的 MCP 地址、Token 与客户端配置示例。

## Web 使用介绍

| 页面 | 说明 |
| --- | --- |
| `/` | 免登录首页，介绍工具箱并提供「去上传」入口 |
| `/app/login`、`/app/register` | 密码登录（支持账号 / 邮箱）、邮箱验证码注册与登录 |
| `/app/set-password` | 邮箱验证码首次注册后强制设置密码 |
| `/app/upload` | 工作台：资源导航、文件上传、文件浏览、目录管理、设置弹窗 |
| `/app/history` | 上传记录、转换记录与活动记录 |
| `/app/users` | 管理员管理系统账号（仅账号模式开启时显示） |
| `/app/analytics` | 管理员站点分析（仅账号模式开启时显示）：PV/UV、来源归因、语言分布与转化漏斗 |

- **设置弹窗**（管理员）：CDN 基址、代理开关、账号模式、列表 / 网格视图、格式转换与并发数、「开启前端格式处理」（Web 上传改由浏览器 Canvas 完成转换与缩略图，MCP 仍走服务端）、单文件上限（1 ~ 100 MB，默认 20 MB）、邮箱注册 / 验证码登录开关及 oqumail 配置与测试邮件。
- **推广与统计**：公开页面输出 canonical、OG / Twitter Card、JSON-LD，并提供 `/robots.txt`、`/sitemap.xml`、`/og.png`；通过 `utm_source` / `utm_medium` / `utm_campaign` 或 Referer 记录首访来源（匿名 Cookie 保存），管理员可在 `/app/analytics` 按 7 / 30 / 90 天查看匿名聚合数据。统计不采集 IP、邮箱、文件名或令牌，无需第三方追踪脚本。
- **首页与工作台**：`/` 不需要登录，所有功能操作集中在 `/app` 下；退出登录后跳转首页。

## MCP 接入

MCP 服务地址为 `http://127.0.0.1:8080/mcp`（公网部署时通过 `IMG_HUB_MCP_BASE_URL` 指定对外地址）。在 Web 工作台「MCP 接入」弹窗中可复制当前系统账号的 Bearer Token。

客户端配置示例（Cursor / Claude Desktop / Cline）：

```json
{
  "mcpServers": {
    "img-hub": {
      "url": "https://imghub.redtea.top/mcp",
      "headers": {
        "Authorization": "Bearer <YOUR_MCP_TOKEN>"
      }
    }
  }
}
```

可用工具（8 个）：

| 工具 | 用途 |
| --- | --- |
| `upload_image` | 上传文件到已登记仓库并返回 CDN 链接 |
| `get_image_url` | 由 SHA-256 或仓库路径生成 CDN 链接 |
| `list_assets` | 查询本地上传记录 |
| `list_files` | 列出仓库目录中的文件与子目录 |
| `create_directory` | 在仓库中创建目录 |
| `delete_file` | 删除仓库中的指定文件 |
| `get_repo` | 查询仓库基本信息 |
| `list_repositories` | 列出已登记仓库及其归属账号 |

账号与仓库的登记、管理在 Web 界面完成，不通过 MCP 暴露。

## 配置说明

复制 `.env.example` 为 `.env` 即可按需调整；不设置也能直接启动。GitHub 账号、Token、仓库、代理与 CDN 偏好等均持久化在 SQLite（默认 `data/img-hub.db`），由后台管理。

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `IMG_HUB_PORT` | `8080` | 监听端口（纯数字，不带冒号；兼容旧 `IMG_HUB_ADDR`） |
| `IMG_HUB_DB` | `data/img-hub.db` | SQLite 数据库路径 |
| `IMG_HUB_MAX_BYTES` | `20971520` | 单文件上限（字节），最大 100 MB，可在后台覆盖 |
| `IMG_HUB_GIT_DATA_THRESHOLD` | `1048576` | 超过该值改用 Git Data API（字节） |
| `IMG_HUB_CDN_BASE` | `https://cdn.jsdelivr.net` | CDN 基址 |
| `IMG_HUB_COMMITTER_NAME` | `imghub.redtea.top` | Git 提交者名称 |
| `IMG_HUB_COMMITTER_EMAIL` | `service@redtea.top` | Git 提交者邮箱 |
| `IMG_HUB_PROXY` | 空 | 全局兜底代理，支持 `http` / `https` / `socks5` / `socks5h` |
| `IMG_HUB_PROXY_USERNAME` / `IMG_HUB_PROXY_PASSWORD` | 空 | 代理认证 |
| `IMG_HUB_MCP_PATH` | `/mcp` | MCP 路由挂载路径 |
| `IMG_HUB_MCP_BASE_URL` | 按端口推导 | 对外展示的 MCP 地址前缀，如 `https://imghub.redtea.top` |
| `IMG_HUB_AUTH_TOKEN` | 空 | 可选访问令牌，保护 `/mcp` 与 Web 访问 |
| `IMG_HUB_ALLOWED_ORIGINS` | 空 | 逗号分隔的 MCP Origin 白名单 |

```bash
# 构建与测试
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./... -count=1
```

## 目录结构

```text
cmd/img-hub/                 程序入口
internal/imagehub/           核心服务：配置、数据库、GitHub、图像/视频处理、MCP 工具、邮件
internal/imagehub/web/       Web 路由、模板、静态资源与 i18n（通过 go:embed 嵌入）
internal/ginmcp/             嵌入的 Gin MCP 框架
```

## 许可与授权

本项目采用 **MIT 许可（版权归 service@redtea.top）并附公开部署条款**，详见 [LICENSE](LICENSE)。

- 个人使用、内部部署、修改与分发遵循 MIT 条款。
- **如需将本项目部署为面向公众开放的服务（绑定公网域名、向第三方提供图床或 MCP 服务），须事先获得 redtea.top 的书面授权**，联系邮箱：<service@redtea.top>。

## 站点信息与法律文档

公开服务配套的中英双语关于我们与法律文本位于 `internal/imagehub/web/docs/`，并在 Web 端以免登录页面提供（支持中英文切换，页面底部统一展示版权信息 `© 2026 redtea.top · 红茶图床工具箱`）：

| 文档 | 中文 | English | Web 页面 |
| --- | --- | --- | --- |
| 关于我们 | [about.zh.md](internal/imagehub/web/docs/about.zh.md) | [about.en.md](internal/imagehub/web/docs/about.en.md) | `/about` |
| 服务条款 | [terms.zh.md](internal/imagehub/web/docs/legal/terms.zh.md) | [terms.en.md](internal/imagehub/web/docs/legal/terms.en.md) | `/terms` |
| 隐私政策 | [privacy.zh.md](internal/imagehub/web/docs/legal/privacy.zh.md) | [privacy.en.md](internal/imagehub/web/docs/legal/privacy.en.md) | `/privacy` |
| 免责声明 | [disclaimer.zh.md](internal/imagehub/web/docs/legal/disclaimer.zh.md) | [disclaimer.en.md](internal/imagehub/web/docs/legal/disclaimer.en.md) | `/disclaimer` |

这些文本为通用起草稿，正式公开运营前请结合实际业务与适用法域由专业律师审阅确认。

## 联系

问题反馈与公开服务授权：<service@redtea.top>
