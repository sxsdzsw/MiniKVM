# PROGRESS.md — MiniKVM 开发进度

## 当前状态
- **阶段**：项目初始化与核心架构搭建完成（Phase 1 + Phase 2 核心模块代码已就绪，待本机安装 Go 1.22+ 后执行编译与联调）。

## 已完成
- [x] 创建项目目录结构（`cmd/master`, `cmd/client`, `internal/config`, `internal/proto`, `internal/net`, `internal/input`, `internal/clip`, `docs/`）并初始化 Git 仓库。
- [x] 实现零依赖 `config.yaml` 解析器与示例配置 `config.example.yaml`。
- [x] 实现 `internal/proto` UDP/TCP 二进制协议（鼠标合并位移、按键、鼠标点击/滚轮、焦点切换、媒体键、剪贴板文本/图片/文件元数据、鉴权握手与心跳）。
- [x] 实现 `internal/net` 三通道网络：
  - UDP 5ms 合并采样发送器（Coalescer）与接收器
  - TCP `TCP_NODELAY` 长连接控制通道（含鉴权与自动重连）
  - 独立 HTTP 按需文件服务（带 Token 鉴权与可配置限速，默认 30MB/s）
- [x] 实现 `internal/input`：
  - 罗技 MX Keys 映射引擎（修饰键对调、`ctrl_as_cmd`、媒体键、4 组语义组合键翻译）及单元测试
  - Windows 11 Master 低级钩子（`WH_MOUSE_LL` / `WH_KEYBOARD_LL`、边缘切换、光标隐藏锁定、逃生舱热键 `Ctrl+Alt+Shift+1/2/3`、焦点在 Mac 时吞掉本地按键）
  - macOS Client CGO 注入层（CoreGraphics `CGEventPost`、IOKit/AppKit `NX_KEYTYPE_*` 媒体键）
- [x] 实现 `internal/clip`：
  - 防循环控制器（`origin_device_id` + SHA-256 Hash + 抑制下次变更）
  - gzip 压缩/解压与按需 HTTP 文件拉取器（Lazy Transfer）
  - Windows (`CF_UNICODETEXT` / `CF_DIB` / `CF_HDROP`) 与 macOS (`NSPasteboard`) 平台适配层
- [x] 编写 `cmd/master` 与 `cmd/client` 入口程序与核心单元测试。

## 待办 / 下一步
- [ ] 在本机安装 Go 1.22+（`brew install go`）并运行 `make test`、`make build-client`、`make build-master` 验证编译与单测。
- [ ] 在 Windows 11 实机上测试低级钩子边缘切换、`Win`/`Alt+Tab` 吞键及多显示器坐标边界。
- [ ] 在两台 macOS 上授予辅助功能权限，实测 UDP 鼠标流畅度、MX Keys 映射及大文件按需拉取限速效果。
- [ ] 按需补充 Windows/macOS 系统托盘状态图标（保持无重型 GUI 依赖）。
