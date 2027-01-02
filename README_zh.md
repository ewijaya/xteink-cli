<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/logo-light.png">
  <img src="docs/logo-light.png" alt="xteink-cli" width="370">
</picture>

<br />

**非官方的 XTEINK XT-Cloud 命令行工具、终端界面（TUI）和 MCP 服务器，供你和你的 AI 助手使用。**

[English](README.md) · 简体中文

</div>

通过 XT-Cloud，把电子书、网页文章、笔记、字体和墨水屏壁纸发送到运行官方 **Licorice OS** 的 XTEINK 阅读器（`X3`、`X4`、`X4Pro`）；把阅读进度和书签导出为 Markdown/JSON；并把阅读器接入 Claude Code、Codex 以及任何 MCP 客户端。

<p align="center">
  <img src="docs/tui-preview-zh.png" width="100%" alt="xteink tui 书库中的阅读进度、阅读时长、书签数量和快捷键" /><br />
  <em><code>xteink tui</code> 的书库界面，使用示例数据。</em>
</p>

> [!NOTE]
> **非官方项目。** `xteink-cli` 是社区开发的 XT-Cloud 客户端，与 XTEINK 官方没有关联，也未获其认可。

## 固件兼容性

- **支持：** 官方 **Licorice OS（XTOS）**，并已绑定 XT-Cloud。
- **不支持：** 不连接 XT-Cloud 的社区固件，例如 **CrossPoint** 或 **CrossInk**。（离线的 `xteink wallpaper` 转换不加 `--send` 时仍可在本地生成 `.xth`/`.xtg` 文件。）

## 界面语言

当系统语言为中文时（`LANG`、`LC_ALL` 或 `LC_MESSAGES` 以 `zh` 开头），提示信息、常见错误和 TUI 会自动显示简体中文。也可以手动指定：

```bash
export XTEINK_LANG=zh   # 简体中文
export XTEINK_LANG=en   # English
```

`--json` 输出、错误代码（如 `not_authenticated`）和命令参数始终保持英文，方便脚本和 AI 助手解析。命令的 `--help` 帮助文本目前仍为英文。

## 功能

- 📤 **发送文件**：`.epub`、`.txt`、`.xtc`、`.xtch`、`.xtcz`、`.pdf`、`.mobi`、`.azw3`、图片、字体（`.ttf`、`.otf`、`.xtf`、`.xtsf`）和 `.xtapp` 应用包，支持秒传（相同文件无需重复上传）
- 🌐 **发送网页**：提取网页正文并发送（可加 `--summary` 生成摘要）
- 📝 **发送笔记和剪贴板**：快速笔记，或把剪贴板内容直接发送到 `/Pushed Books/`
- 📚 **阅读进度和书签**：查看 XT-Cloud 书库、阅读时长、完成情况和摘录
- 🗂️ **导出 Markdown/JSON**：导出到 Obsidian、Notion，或按书拆分为多个带 YAML 头信息的文件
- 🖼️ **墨水屏壁纸**：纯 Go 实现的缩放、裁剪、调色、抖动，并生成原生 `.xth`（4 级灰度）和 `.xtg`（1 位黑白）文件
- 🖥️ **终端界面**：`xteink tui`，可浏览书库、发送内容、查看任务和管理设备
- ☁️ **云端任务队列**：查看、等待（`--wait` / `tasks watch`）和取消待投递的任务
- 🔐 **安全保存凭据**：只保存到系统钥匙串或受管密钥存储，无法安全保存时直接拒绝，绝不明文保存；支持海外（`cc`）和中国大陆（`cn`）两个区域
- 🤖 **为 AI 助手设计**：稳定的 `--json` 格式、语义化退出码、本地 `xteink mcp` 服务器和自带的 `SKILL.md`

## 安装

### Homebrew（macOS / Linux）

```bash
brew install ewijaya/tap/xteink-cli
```

### 安装脚本（macOS / Linux）

脚本会先用发布页的 `checksums.txt` 校验下载文件，校验失败则不安装。

```bash
curl -fsSL https://raw.githubusercontent.com/ewijaya/xteink-cli/main/install.sh | sh
```

### Go 安装（macOS / Linux / Windows）

```bash
go install github.com/ewijaya/xteink-cli/cmd/xteink@latest
```

Windows 用户也可以从 [发布页](https://github.com/ewijaya/xteink-cli/releases/latest) 下载 `xteink_<版本>_windows_amd64.zip`。

## 快速开始

### 1. 登录

**手机号或邮箱 + 密码**（中国大陆账号通常使用这种方式）：

```bash
xteink login
xteink login --region cn   # 直接使用中国大陆区域
```

默认使用 `--region auto`：先尝试海外区域，再尝试中国大陆区域。

**Google / Apple 登录的账号（没有密码）：**

1. 在 [xtcloud.xteink.com/device](https://xtcloud.xteink.com/device)（海外）或 [www.xteink.cn/device](https://www.xteink.cn/device)（中国大陆）登录。
2. 打开浏览器开发者工具的控制台（Console），运行 `localStorage.getItem('xt_token')`。
3. 运行下面的命令，并粘贴结果（带不带引号都可以）：

```bash
xteink login --token -
```

### 2. 检查账号和设备

```bash
xteink doctor
xteink devices
```

### 3. 发送第一个文件、网页或笔记

```bash
xteink send ./book.epub
xteink send ./books/*.epub          # 一次发送多个文件，某个失败不影响其他文件
xteink send --url 'https://example.com/essay'
xteink send --text '你好，XTEINK' --title '快速笔记'
```

> [!TIP]
> XT-Cloud 通过云端队列投递。`xteink send` 会立即返回"已加入队列"，阅读器联网后自动下载。加 `--wait` 或运行 `xteink tasks watch` 可以查看投递进度。大文件或网络较慢时，可用 `--timeout 30m` 延长每个文件的时间限制（默认 10 分钟）。

## 终端界面

```bash
xteink tui
```

| 按键 | 作用 |
| --- | --- |
| `1`–`4` 或 `Tab` | 切换视图：**书库**、**发送**、**任务**、**设备** |
| `j` / `k` 或 `↑` / `↓` | 移动选择 |
| `/` | 按书名筛选 |
| `Enter` | 打开书签（书库）、发送（发送）、设为默认设备（设备） |
| `e` | 把选中的书和书签导出为 Markdown |
| `Ctrl+T` | 切换发送模式（**文件路径** / **网页链接** / **文字笔记**） |
| `x` | 取消选中的云端任务（任务） |
| `r` | 从 XT-Cloud 刷新 |
| `q` | 退出 |

## 常用命令

所有命令都支持 `--json`（供脚本和 AI 助手使用）、`-d/--device`（指定阅读器）和 `-v/--verbose`（输出已脱敏的 HTTP 日志）。

| 任务 | 命令 |
| --- | --- |
| 登录（密码或 `--token -`） | `xteink login` |
| 诊断 API、登录、设备和队列 | `xteink doctor` |
| 查看当前账号和登录有效期 | `xteink whoami` |
| 列出设备 / 设置默认设备 | `xteink devices` · `xteink devices use "XTEINK X4Pro"` |
| 发送电子书、图片、字体或 `.xtapp` | `xteink send ./book.epub` |
| 只预览，不上传 | `xteink send ./book.epub --dry-run` |
| 提取并发送网页 | `xteink send --url 'https://example.com/essay'` |
| 发送笔记或管道输入 | `pbpaste \| xteink send --text - --title '剪贴板'` |
| 查看、等待或取消云端任务 | `xteink tasks` · `xteink tasks watch` · `xteink tasks rm <id>` |
| 查看书库和阅读进度 | `xteink books` · `xteink books --search "三体"` |
| 查看书签和摘录 | `xteink bookmarks` · `xteink bookmarks "三体"` |
| 导出阅读笔记 | `xteink export --out reading.md` · `xteink export --split --out ./vault` |
| 生成并发送壁纸 | `xteink wallpaper ./photo.jpg --dither-algo atkinson --send` |
| 启动终端界面 | `xteink tui` |
| 运行 MCP 服务器 | `xteink mcp` |

## 导出阅读进度和书签

```bash
xteink export --out reading-notes.md          # 单个 Markdown 文件
xteink export --split --out ./reading-vault   # 每本书一个文件，外加 INDEX.md
xteink export --format json --out library.json
xteink export --bookmarks-only --out highlights.md
```

## 墨水屏壁纸

按已绑定设备的分辨率生成（X4/X4Pro 为 `480×800`，X3 为 `528×792`）：

```bash
xteink wallpaper ./photo.jpg --dither-algo atkinson --contrast 12 --preview ./preview.png
xteink wallpaper ./photo.jpg --send
xteink wallpaper ./sketch.png --format xtg --fit contain --bg white --sharpen 20
```

## AI 助手和 MCP

请先在自己的终端里运行 `xteink login`，这样凭据不会进入聊天记录。`xteink mcp` 故意不提供登录工具。

```bash
claude mcp add -s user xteink -- xteink mcp   # Claude Code
codex mcp add xteink -- xteink mcp            # Codex
xteink mcp --allow-dir ~/Books                # 只允许读取指定目录
xteink mcp --read-only                        # 只读模式
```

### JSON 格式和退出码

`--json` 返回 `{ "ok": true, "data": ... }` 或 `{ "ok": false, "error": { "code": "...", "message": "..." } }`。

| 退出码 | 含义 |
| --- | --- |
| `0` | 成功 |
| `1` | 一般错误 |
| `2` | 用法或参数错误 |
| `3` | 找不到设备或资源，或设备不明确 |
| `4` | 未登录或会话已过期 |
| `5` | XT-Cloud / OSS 上游错误 |

## 环境变量

| 变量 | 用途 |
| --- | --- |
| `XTEINK_LANG` | 界面语言：`zh`（简体中文）或 `en`（English） |
| `XTEINK_TOKEN` / `XT_TOKEN` | 直接指定令牌（CI / 无界面环境） |
| `XTEINK_REGION` | 指定区域（`cc` 或 `cn`） |
| `XTEINK_BASE_URL` | 自定义 API 地址 |
| `XTEINK_CONFIG_DIR` | 替代默认配置目录 `~/.config/xteink-cli` |
| `XTEINK_NO_KEYRING` | 设为 `1` 可停用系统钥匙串，此时需要可写的受管密钥目录 |

## 更多文档

以下文档目前为英文：[使用指南](docs/usage.md) · [终端界面](docs/tui.md) · [壁纸](docs/wallpaper.md) · [MCP 服务器](docs/mcp.md) · [无界面中继](docs/headless-relay.md)

## 许可证

[MIT](LICENSE)
