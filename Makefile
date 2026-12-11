.PHONY: all test build-win build-mac clean

all: build-mac build-win

test:
	go test -v ./internal/clip ./internal/config ./internal/input ./internal/proto

# Single portable Windows executable (no console window, no extra scripts needed)
build-win:
	@mkdir -p bin
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o bin/MiniKVM.exe ./cmd/minikvm

# Single clickable macOS .app bundle (native NSWindow + WKWebView + menu bar + custom AppIcon)
build-mac:
	@mkdir -p bin/MiniKVM.app/Contents/MacOS bin/MiniKVM.app/Contents/Resources
	CGO_ENABLED=1 go build -trimpath -o bin/MiniKVM.app/Contents/MacOS/MiniKVM ./cmd/minikvm
	@if [ -f assets/AppIcon.icns ]; then cp assets/AppIcon.icns bin/MiniKVM.app/Contents/Resources/AppIcon.icns; fi
	@printf '<?xml version="1.0" encoding="UTF-8"?>\n<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n<plist version="1.0">\n<dict>\n\t<key>CFBundleName</key>\n\t<string>MiniKVM</string>\n\t<key>CFBundleDisplayName</key>\n\t<string>MiniKVM</string>\n\t<key>CFBundleIdentifier</key>\n\t<string>com.minikvm.app</string>\n\t<key>CFBundleVersion</key>\n\t<string>1.0.0</string>\n\t<key>CFBundleShortVersionString</key>\n\t<string>1.0.0</string>\n\t<key>CFBundleExecutable</key>\n\t<string>MiniKVM</string>\n\t<key>CFBundleIconFile</key>\n\t<string>AppIcon</string>\n\t<key>CFBundlePackageType</key>\n\t<string>APPL</string>\n\t<key>LSMinimumSystemVersion</key>\n\t<string>12.0</string>\n\t<key>NSHighResolutionCapable</key>\n\t<true/>\n\t<key>NSLocalNetworkUsageDescription</key>\n\t<string>MiniKVM 需要访问局域网以连接同一网络下的其他电脑进行键鼠与剪贴板共享。</string>\n</dict>\n</plist>\n' > bin/MiniKVM.app/Contents/Info.plist
	@codesign --force --deep --sign - bin/MiniKVM.app >/dev/null 2>&1 || true

clean:
	rm -rf bin
