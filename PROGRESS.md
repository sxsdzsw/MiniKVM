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

## 待办 / 下一步
- [ ] 在 macOS 上执行 `git pull && make test && make all` 编译新版 `MiniKVM.app` 与 `MiniKVM.exe`，并替换双端程序实机验证切屏与中文输入法体验。
- [ ] 在 Windows 11 + 两台 macOS 实机局域网联调。
