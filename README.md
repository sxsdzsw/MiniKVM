# MiniKVM (Win Master + Dual Mac Clients)

轻量级、低延迟的局域网键鼠与剪贴板共享工具，专为 **1 台 Windows 11 主控端（接罗技 MX Keys）+ 2 台 macOS 被控端（Wi-Fi）** 的固定桌面拓扑设计。

## 架构特点

- **零外部 Go 依赖**：纯 Go 1.22+ 标准库实现（Windows 端使用 `syscall` 调用 Win32 API，无需 CGO；macOS 端使用 CGO 调用 CoreGraphics / IOKit / AppKit）。
- **三通道分离防 Wi-Fi 卡顿**：
  1. **UDP 鼠标移动通道**：Master 端每 `5ms` 合并采样（Coalescing）发送相对位移 `(dx, dy)`，丢包不重传，消除 TCP 队头阻塞。
  2. **TCP 控制通道（`TCP_NODELAY`）**：传输键盘事件、鼠标按键/滚轮、焦点切换、剪贴板文本/图片（gzip 压缩）及文件元数据。
  3. **独立 HTTP 文件传输通道**：按需流式下载（Lazy Transfer），内置令牌桶限速（默认 `30 MB/s`），避免大文件传输拖慢无线鼠标。
- **罗技 MX Keys 专属映射与逃生舱热键**：
  - `Ctrl + Alt + Shift + 1`：强制切回 Windows
  - `Ctrl + Alt + Shift + 2`：强制切至 Mac 1
  - `Ctrl + Alt + Shift + 3`：强制切至 Mac 2
  - 支持修饰键对调（`Left Alt -> Command`、`Left Win -> Option`、`Ctrl -> Control`，可选 `ctrl_as_cmd: true`）、媒体键（`NX_KEYTYPE_*`）和语义组合键翻译（`Win+Shift+S`、`Win+Tab`、`Win+.`、`Win+L`）。

## 目录结构

```text
MiniKVM/
├── cmd/
│   ├── master/          # Windows 11 主控端入口
│   └── client/          # macOS 被控端入口
├── internal/
│   ├── config/          # config.yaml 解析与校验（零外部依赖）
│   ├── proto/           # UDP/TCP 二进制协议定义与编解码
│   ├── net/             # UDP 合并发送、TCP 控制通道、限速 HTTP 文件服务
│   ├── input/           # 平台输入钩子/模拟（_windows.go / _darwin.go）与 MX Keys 映射
│   └── clip/            # 跨平台剪贴板监听、防循环与按需文件拉取
├── docs/
│   └── REQUIREMENTS.md  # 原始需求规范
├── config.example.yaml  # 配置文件示例
└── Makefile
```

## 快速开始

### 1. 准备配置文件
```bash
cp config.example.yaml config.yaml
# 按实际局域网 IP 修改 master 与 mac1/mac2 配置，并统一 shared_secret
```

### 2. 编译

需要 Go 1.22+（macOS 编译 Client 需安装 Xcode Command Line Tools）：

```bash
# 编译 Windows 11 主控端（可在 Mac 或 Windows 直接交叉编译）
make build-master

# 在 macOS 上编译被控端
make build-client

# 运行单元测试（协议、配置、限速、MX Keys 映射、剪贴板防循环）
make test
```

### 3. 运行与权限

- **Windows 11（Master）**：运行 `bin/minikvm-master.exe -config config.yaml`。如需控制管理员权限窗口，请以管理员身份运行。
- **macOS（Client 1 / Client 2）**：运行 `./bin/minikvm-client -config config.yaml`，并首次在 **系统设置 -> 隐私与安全性 -> 辅助功能（Accessibility）** 中授权终端或 `minikvm-client` 控制电脑。
