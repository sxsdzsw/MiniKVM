# Project: MiniKVM (Win Master + Dual Mac Clients)

## 1. 目标与固定拓扑
开发一个轻量级、低延迟的局域网键鼠与剪贴板共享工具，专为以下固定环境定制（无需考虑 Linux，无需复杂图形配置界面，配置文件用 `config.yaml`）：
- **Master（主控端）**：1 台 Windows 11（有线连接，接罗技 MX Keys 键盘与鼠标）。
- **Client（被控端）**：2 台 macOS（Wi-Fi 连接）。

## 2. 技术栈
- **语言**：Go 1.22+
- **Windows 底层**：Win32 API (`SetWindowsHookEx` / `WH_MOUSE_LL` / `WH_KEYBOARD_LL` / Clipboard API)
- **macOS 底层**：CGO 调用 CoreGraphics (`CGEventPost`)、IOKit (`NX_KEYTYPE_*` 媒体键) 及 AppKit (`NSPasteboard`)
- **无 GUI 依赖**：纯命令行 + 简单系统托盘即可，所有屏幕排列和设备 IP 写在 `config.yaml`。

## 3. 网络与低延迟架构（防 Wi-Fi 卡顿）
采用三通道分离设计：
1. **鼠标移动通道（UDP）**：
   - Master 端对高回报率鼠标事件做 **合并采样（Coalescing）**，每 5ms 汇总发送一次最新相对位移 `(dx, dy)`。
   - 丢包不重传，彻底避免 TCP 队头阻塞导致的无线卡顿。
2. **按键与控制通道（TCP + `TCP_NODELAY`）**：
   - 传输键盘按下/抬起、鼠标点击/滚轮、焦点切换指令、剪贴板元数据。
3. **文件传输通道（独立 HTTP 服务）**：
   - 仅在粘贴文件时按需建立流式下载，与控制通道隔离；支持基础限速（如默认限速 30MB/s），防止占满 Wi-Fi 导致鼠标掉帧。

## 4. 核心功能规范

### Phase 1：键鼠共享与罗技 MX Keys 映射
- **屏幕边缘切换**：鼠标触碰 `config.yaml` 定义的左/右边界时，Master 锁定本地指针、隐藏光标，并将焦点切换至对应 Mac。
- **逃生舱热键（最高优先级，永不转发）**：
  - `Ctrl + Alt + Shift + 1`：强制切回 Windows
  - `Ctrl + Alt + Shift + 2`：强制切至 Mac 1
  - `Ctrl + Alt + Shift + 3`：强制切至 Mac 2
- **焦点在 Mac 时**：Windows 钩子必须拦截并吞掉所有按键（包括 `Win` 键、`Alt+Tab`），防止误触本机菜单。
- **罗技 MX Keys 映射规则（Win -> Mac）**：
  - 修饰键对调：`Left Alt` -> `Command`，`Left Win` -> `Option`，`Ctrl` -> `Control`（可在配置中开启 `ctrl_as_cmd: true`）。
  - 标准媒体键（音量/静音/播放暂停/切歌）：转发为 macOS 系统媒体键事件。
  - 语义组合键翻译表：
    - `Win + Shift + S` -> `Cmd + Shift + 4`（截图）
    - `Win + Tab` -> `Ctrl + Up`（调度中心）
    - `Win + .` -> `Ctrl + Cmd + Space`（表情）
    - `Win + L` -> `Ctrl + Cmd + Q`（锁屏）

### Phase 2：跨端剪贴板与按需文件传输
- **文本与图片**：监听剪贴板变化，压缩后通过 TCP 通道自动同步。
- **文件按需拉取（Lazy Transfer）**：
  - 复制文件时（Win `CF_HDROP` / Mac `NSPasteboardTypeFileURL`），**不立刻传输文件内容**，只同步文件元数据（文件名、大小、下载 URL、Token）。
  - 目标端按下粘贴时，向源端内置 HTTP 服务发起流式拉取并写入本地临时目录/目标路径。
- **防循环触发**：每次同步携带 `origin_device_id` 和内容 Hash，收到外部同步写入剪贴板时，忽略下一次剪贴板变更事件。

## 5. 目录结构约定
/cmd/master      # Windows 主控端入口
/cmd/client      # macOS 被控端入口
/internal/proto  # UDP/TCP 二进制协议定义
/internal/net    # 网络收发与 HTTP 文件服务
/internal/input  # 平台相关的输入钩子与模拟（按 _windows.go / _darwin.go 隔离）
/internal/clip   # 跨平台剪贴板监听与防循环逻辑
config.example.yaml
