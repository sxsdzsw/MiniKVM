.PHONY: all test build-win build-mac clean

all: build-mac build-win

test:
	go test -v ./internal/clip ./internal/config ./internal/dnd ./internal/input ./internal/net ./internal/proto ./internal/unlock ./cmd/minikvm

# Single portable Windows executable (no console window, no extra scripts needed)
build-win:
	@mkdir -p bin
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o bin/MiniKVM.exe ./cmd/minikvm

# Single clickable macOS Universal .app bundle (arm64 + x86_64, macOS 12.0+, native NSWindow + WKWebView + menu bar)
build-mac:
	@mkdir -p bin/MiniKVM.app/Contents/MacOS bin/MiniKVM.app/Contents/Resources
	MACOSX_DEPLOYMENT_TARGET=12.0 CGO_ENABLED=1 GOARCH=arm64 CGO_CFLAGS="-mmacosx-version-min=12.0" CGO_LDFLAGS="-mmacosx-version-min=12.0" go build -trimpath -o bin/MiniKVM_arm64 ./cmd/minikvm
	MACOSX_DEPLOYMENT_TARGET=12.0 CGO_ENABLED=1 GOARCH=amd64 CGO_CFLAGS="-mmacosx-version-min=12.0" CGO_LDFLAGS="-mmacosx-version-min=12.0" go build -trimpath -o bin/MiniKVM_amd64 ./cmd/minikvm
	lipo -create -output bin/MiniKVM.app/Contents/MacOS/MiniKVM bin/MiniKVM_arm64 bin/MiniKVM_amd64
	@rm -f bin/MiniKVM_arm64 bin/MiniKVM_amd64
	@if [ -f assets/AppIcon.icns ]; then cp assets/AppIcon.icns bin/MiniKVM.app/Contents/Resources/AppIcon.icns; fi
	@printf '<?xml version="1.0" encoding="UTF-8"?>\n<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n<plist version="1.0">\n<dict>\n\t<key>CFBundleName</key>\n\t<string>MiniKVM</string>\n\t<key>CFBundleDisplayName</key>\n\t<string>MiniKVM</string>\n\t<key>CFBundleIdentifier</key>\n\t<string>com.minikvm.app</string>\n\t<key>CFBundleVersion</key>\n\t<string>1.1.11</string>\n\t<key>CFBundleShortVersionString</key>\n\t<string>1.1.11</string>\n\t<key>CFBundleExecutable</key>\n\t<string>MiniKVM</string>\n\t<key>CFBundleIconFile</key>\n\t<string>AppIcon</string>\n\t<key>CFBundlePackageType</key>\n\t<string>APPL</string>\n\t<key>LSMinimumSystemVersion</key>\n\t<string>12.0</string>\n\t<key>NSHighResolutionCapable</key>\n\t<true/>\n\t<key>NSLocalNetworkUsageDescription</key>\n\t<string>MiniKVM 需要访问局域网以连接同一网络下的其他电脑进行键鼠、剪贴板与跨屏拖放共享。</string>\n\t<key>NSAppleEventsUsageDescription</key>\n\t<string>MiniKVM 需要读取访达窗口当前文件夹路径，以便跨屏拖放大文件松手后自动放入目标文件夹。</string>\n</dict>\n</plist>\n' > bin/MiniKVM.app/Contents/Info.plist
	@codesign --force --deep --sign - bin/MiniKVM.app >/dev/null 2>&1 || true
	@rm -f bin/MiniKVM-macOS.zip
	@ditto -c -k --sequesterRsrc --keepParent bin/MiniKVM.app bin/MiniKVM-macOS.zip

clean:
	rm -rf bin
