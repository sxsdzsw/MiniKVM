# PROGRESS.md — MiniKVM 开发进度

## 当前状态
- **阶段**：`v1.1.11` 已完成 macOS 主控端光标锁定隐藏、macOS 切屏快捷键/界面适配及 Mac ↔ Win 跨屏纵坐标对齐修复，双端成品已重新编译并已更新本机 `/Applications/MiniKVM.app`。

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

- [x] **v1.1.10 修复 Windows/macOS 双端同步解锁缺陷**：
  - 修复 Windows 64 位 `WTSINFOEXW` 结构体缺少 4 字节对齐填充导致 `SessionFlags` 读偏（永远误判 `Locked: true`）的问题，并补充 `unlock_windows_test.go` 布局单测。
  - 修复 Windows `MiniKVMHelper` 服务直接指向桌面 exe 导致无法覆盖更新或移动文件后服务失效的问题，安装时自动复制到稳定路径 `%ProgramData%\MiniKVM\MiniKVMHelper.exe`；`Winlogon` 解锁补全硬件扫描码 `WScan`、输入框清空与退避重试。
  - 修复 macOS `unlock_darwin.m` 在 `loginwindow` 锁屏密码框使用 `keyCode=0` 注入 Unicode 失效的问题：改用完整 US ANSI 硬件虚拟键码 + `Shift` 修饰位输入，Keychain 增加 `kSecAttrAccessibleAfterFirstUnlock`，唤醒阶段增加鼠标微移与最长 1.1s 等待、输入前 `Cmd+A + Delete` 清空残留并支持 1 次自动退避重试。
  - 增强 `TriggerAutoUnlock` 在收到 `peer_unlock` 信号但未开启开关/未存凭据时的中文日志提示。
  - 已知环境备注：本机 Windows 未安装 Go 工具链，需在 macOS 端执行 `git pull && make test && make all` 编译两端并实机回归验证。

- [x] **v1.1.11 修复 macOS 主控端光标锁定、快捷键适配与跨屏纵坐标对齐**：
  - 修复 macOS 主控切到远端后 Mac 光标仍在屏幕上移动的问题：`master_darwin.m` 启用后台光标控制（`SetsCursorInBackground` + `CGDisplayHideCursor`/`CGDisplayShowCursor`），将锚点定在主屏中心避开触发角，设置零抑制延迟，并在远端鼠标回调中过滤刚切入瞬间的 warp 跳变且对漂移光标持续重钉锚点。
  - 修复 macOS 主控端切屏快捷键与界面文案：`master_darwin.go` 新增 `matchDarwinEscapeSlot` 支持 `⌃⌥1/2/3`（向下兼容 `⌃⌥⇧1/2/3`、外接 Win 键盘交换键位后的 `⌃⌘⇧1/2/3`，并兼容主键盘与小键盘数字键），补充 `master_darwin_test.go` 单测；`webui.go` 按 `app_os` 动态渲染 macOS / Windows 快捷键页、实时设备名及权限提示横幅。
  - 修复 Mac ↔ Win 跨屏纵坐标错位/入屏竞态：`client_windows.go` 通过 `EnumDisplayMonitors` 按入屏/回边所在边缘显示器高度精确映射 `normY`，并在 `OnFocusEnter` 中先释放残留按键与 `SetCursorPos` 定位后再一次性激活 `focused`，消除首帧 UDP 竞态；`master_darwin.m` 按光标所在显示器纵坐标计算 `normY`；`server_core.go` 先锁定本机光标再开启 UDP 转发并在日志输出切入高度百分比。
  - 已在 macOS 端完成相关单测、Windows 交叉编译校验与 `make all` 双端构建（`bin/MiniKVM.app`、`bin/MiniKVM-macOS.zip`、`bin/MiniKVM.exe`）。

## 待办 / 下一步
- [ ] 将新编译的 `bin/MiniKVM.exe`（v1.1.11）更新至 Windows 端，实机验证 Mac → Win 跨屏纵坐标一致性、远端光标锁定与 `⌃⌥1/2/3` 快捷键切换。
- [ ] 在家庭环境（Mac 主控 + Windows 被控）与公司环境实机验证跨屏拖放与自动解锁体验。
