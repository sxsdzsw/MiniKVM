# PROGRESS.md — MiniKVM 开发进度

## 当前状态
- **阶段**：Phase 1 + Phase 2 全量功能（含图片剪贴板双向转换、Windows `CF_HDROP` 写入与原生系统托盘）已全部实现，准备进行 Go 工具链编译与单元测试验证。

## 已完成
- [x] 创建项目目录结构（`cmd/master`, `cmd/client`, `internal/config`, `internal/proto`, `internal/net`, `internal/input`, `internal/clip`, `internal/tray`, `docs/`）并初始化 Git 仓库。
- [x] 实现零依赖 `config.yaml` 解析器与示例配置 `config.example.yaml`。
- [x] 实现 `internal/proto` UDP/TCP 二进制协议（鼠标合并位移、按键、鼠标点击/滚轮、焦点切换、媒体键、剪贴板文本/图片/文件元数据、鉴权握手与心跳）。
- [x] 实现 `internal/net` 三通道网络（5ms UDP 合并采样、TCP `TCP_NODELAY`、默认 30MB/s 限速独立 HTTP 文件服务）。
- [x] 实现 `internal/input`：罗技 MX Keys 映射引擎、Windows 11 低级钩子（边缘切换、隐藏锁定光标、逃生舱 `Ctrl+Alt+Shift+1/2/3`、本地 `Ctrl+V` 按需拉取）与 macOS CGO CoreGraphics/IOKit 注入层。
- [x] 实现 `internal/clip`：防循环控制器、gzip 压缩/解压、按需文件拉取，以及 Windows（`CF_UNICODETEXT` / `PNG` + `CF_DIB` 双向转换 / `CF_HDROP` 读写）与 macOS（`NSPasteboard` 文本、PNG/TIFF 图片、文件 URL）全量适配。
- [x] 实现 `internal/tray`：Windows 原生 `Shell_NotifyIconW` 系统托盘（右键切换焦点与退出）与 macOS 原生 `NSStatusBar` 菜单栏图标（实时显示 Active/Standby 状态与退出），均支持 `-headless` 关闭。

- [x] 实现 Deskflow 级切屏自动释放修饰键与残留按键机制（双端进/出屏、边缘回切、断线重连全覆盖），修复 macOS `activeModFlags` 被语义快捷键污染导致鼠标点击卡键、修复 macOS 修饰键改用标准 `kCGEventFlagsChanged` 以兼容中文输入法、过滤 Windows 搜狗五笔/微软拼音 IME 占位键码（`VK_PROCESSKEY`/`VK_PACKET`）。
- [x] 新增**跨屏无缝拖放复制**（`internal/dnd` + `cmd/minikvm/dnd_flow.go` + `tar` 流式文件夹传输）：双端透明双窗接力（macOS `NSPanel` + Windows 纯 Go COM `IDropTarget`/`IDropSource`/`SHCreateDataObject`），支持文件、多文件、文件夹、图片与文本双向跨屏直拖，超限与提前松手自动转剪贴板兜底防丢。
- [x] 新增**双端自动解锁与 Windows 安全桌面支持**（`internal/unlock` + `internal/tray` 解锁通知）：macOS 钥匙串安全存储与唤醒键入解锁；Windows 单文件内置轻量 `MiniKVMHelper` SYSTEM 服务（一键安装/卸载 + `Winlogon` 安全桌面键鼠注入 + 本机 DPAPI 加密自动输入 PIN/密码），同时支持 Mac/Win 锁屏与解锁双向联动。
- [x] 升级桌面 Web UI：服务端与客户端均新增「拖放与解锁」配置面板，支持加密保存/清除本机解锁凭据及一键安装/卸载 Windows 后台服务。

## 待办 / 下一步
- [ ] 在家庭环境（Mac 主控 + Windows 被控）与公司环境实机验证跨屏拖放与自动解锁体验。
