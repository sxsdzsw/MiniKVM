# AGENTS.md — MiniKVM

## 项目定位
- 名称：MiniKVM（Windows 11 Master + 双 macOS Client 局域网键鼠与剪贴板共享工具）
- 技术栈：Go 1.22+，零外部第三方依赖（仅使用 Go 标准库、Windows Win32 `syscall`、macOS CGO CoreGraphics/IOKit/AppKit）。
- 目标平台：仅支持 Windows 11（Master）与 macOS（Client），不考虑 Linux，不引入重型 GUI 框架。

## 目录规范
- `cmd/master`：Windows 主控端入口
- `cmd/client`：macOS 被控端入口
- `internal/config`：`config.yaml` 解析与校验
- `internal/proto`：UDP/TCP 二进制协议定义
- `internal/net`：三通道网络（UDP 鼠标合并、TCP `TCP_NODELAY`、限速 HTTP 文件服务）
- `internal/input`：平台钩子与事件注入（严格按 `_windows.go` / `_darwin.go` 隔离）及 MX Keys 映射
- `internal/clip`：跨平台剪贴板监听、防循环与按需文件拉取

## 开发与验证约定
- 修改协议或映射逻辑时，必须同步更新对应的 `*_test.go`。
- 构建命令：
  - `make test`
  - `make build-master`（`GOOS=windows GOARCH=amd64 CGO_ENABLED=0`）
  - `make build-client`（macOS 本机 `CGO_ENABLED=1`）
- 严禁提交 `config.yaml`（包含局域网真实 IP 与密钥）、编译产物（`bin/`、`*.exe`）或本地绝对路径。
- 每次完成阶段任务后更新 `PROGRESS.md`。
