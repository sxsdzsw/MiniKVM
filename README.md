# MiniKVM (Win ↔ Mac 全双向局域网 KVM)

轻量级、低延迟的局域网键鼠、剪贴板、**跨屏拖放文件**与**自动解锁**工具，支持 **Win ↔ Mac / Mac ↔ Win / Mac ↔ Mac / Win ↔ Win** 任意组合（单文件部署，零外部 Go 依赖）。

## 核心特性

- **零外部 Go 依赖**：纯 Go 1.22+ 标准库实现（Windows 端使用 `syscall` 调用 Win32 / COM / OLE / DPAPI / SCM，无需 CGO；macOS 端使用 CGO 调用 CoreGraphics / IOKit / AppKit / Security）。
- **三通道分离防 Wi-Fi 卡顿**：
  1. **UDP 鼠标移动通道**：主控端每 `5ms` 合并采样发送相对位移 `(dx, dy)`，丢包不重传，消除 TCP 队头阻塞。
  2. **TCP 控制通道（`TCP_NODELAY`）**：传输键盘、鼠标按键/滚轮、焦点切换、同步锁屏/解锁信号、剪贴板与跨屏拖放元数据。
  3. **独立 HTTP 文件传输通道**：按需流式下载与 `tar` 目录树流式传输，内置限速（默认 `30 MB/s`），支持单文件、多文件与**完整文件夹**，避免大文件传输拖慢无线鼠标。
- **跨屏无缝拖放复制（轻量双窗接力）**：
  - 按住左键拖着文件、多文件、文件夹、图片或文本撞到屏幕边缘，源端隐形窗口自动捕获内容并优雅取消源端拖拽（绝不误移动或删除原文件），经 HTTP 通道落盘真实本地文件后在目标端发起原生 `DoDragDrop` / `NSDraggingSession`，直接拖入 Finder、资源管理器、Chrome、微信等任意应用。
  - 普通拖动软件标题栏撞边不会误切屏；超过直拖阈值（默认 `100 MB`）或提前松手时自动转为后台下载并写入目标剪贴板兜底防丢。
- **双端自动解锁 & 同步解锁**：
  - **macOS 自动解锁**：登录密码仅加密保存在本机钥匙串（绝不经网络传输），对端解锁或鼠标滑入锁屏 Mac 时自动唤醒屏幕并键入密码解锁。
  - **Windows 自动解锁与锁屏/UAC 键鼠操控**：`MiniKVM.exe` 单文件内置轻量 `MiniKVMHelper` SYSTEM 服务（在界面点击「⚙ 拖放与解锁 → 安装并启动服务」一键装卸，或命令行执行 `MiniKVM.exe -install-service`）。安装后支持 Mac 键鼠直接操作 Windows 锁屏界面与 UAC 弹窗，并可通过本机 DPAPI 加密保存的 **Windows Hello PIN 或登录密码** 自动解锁。
- **罗技 MX Keys 专属映射与逃生舱热键**：
  - `Ctrl + Alt + Shift + 1/2/3`：强制切回主控端 / 副机 1 / 副机 2
  - 支持修饰键对调（`Left Alt -> Command`、`Left Win -> Option`、`Ctrl -> Control`，可选 `ctrl_as_cmd: true`）、媒体键（`NX_KEYTYPE_*`）和语义组合键翻译（`Win+Shift+S`、`Win+Tab`、`Win+.`、`Win+L`）。

## 编译与测试

需要 Go 1.22+（编译 macOS Universal 包需在 macOS 上安装 Xcode Command Line Tools）：

```bash
# 运行全部单元测试
make test

# 编译双端成品：bin/MiniKVM.app、bin/MiniKVM-macOS.zip 与 bin/MiniKVM.exe
make all
```

## 快速上手（以家里 Mac 主控 + Windows 被控为例）

1. **Mac（主机）**：解压打开 `MiniKVM.app`，首次及更新后在「系统设置 → 隐私与安全性 → 辅助功能」勾选 `MiniKVM` 并重启；模式选「服务器」，点击「▶ 启动」。
2. **Windows（副机）**：运行 `MiniKVM.exe`，模式选「客户端」，填入 Mac 显示的局域网 IP 并点「连接」。
3. **开启 Windows 自动解锁（推荐）**：在 Windows 端点击「⚙ 拖放与解锁」→ 点击「安装并启动服务」（弹窗点允许 UAC）→ 输入本机 Windows Hello PIN 或登录密码并点「加密保存」。以后 Mac 解锁或鼠标滑入锁屏 Windows 时会自动唤醒并输入 PIN 解锁。
4. **开启跨屏拖放**：默认已开启，直接按住文件/文件夹拖过屏幕边缘即可在另一台电脑松手投放。
