.PHONY: all test build-win build-mac clean

all: build-mac build-win

test:
	go test -v ./internal/clip ./internal/config ./internal/input ./internal/proto

# Windows unified GUI executable (no black console window via -H=windowsgui)
build-win:
	@mkdir -p bin
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o bin/MiniKVM.exe ./cmd/minikvm
	cp scripts/install_win.bat bin/install_win.bat

# macOS unified clickable .app bundle (native NSWindow + WKWebView + menu bar, no Terminal)
build-mac:
	@mkdir -p bin/MiniKVM.app/Contents/MacOS bin/MiniKVM.app/Contents/Resources
	CGO_ENABLED=1 go build -trimpath -o bin/MiniKVM.app/Contents/MacOS/MiniKVM ./cmd/minikvm
	@printf '<?xml version="1.0" encoding="UTF-8"?>\n<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n<plist version="1.0">\n<dict>\n\t<key>CFBundleName</key>\n\t<string>MiniKVM</string>\n\t<key>CFBundleDisplayName</key>\n\t<string>MiniKVM</string>\n\t<key>CFBundleIdentifier</key>\n\t<string>com.minikvm.app</string>\n\t<key>CFBundleVersion</key>\n\t<string>1.0.0</string>\n\t<key>CFBundleShortVersionString</key>\n\t<string>1.0.0</string>\n\t<key>CFBundleExecutable</key>\n\t<string>MiniKVM</string>\n\t<key>CFBundlePackageType</key>\n\t<string>APPL</string>\n\t<key>LSMinimumSystemVersion</key>\n\t<string>12.0</string>\n\t<key>NSHighResolutionCapable</key>\n\t<true/>\n</dict>\n</plist>\n' > bin/MiniKVM.app/Contents/Info.plist

clean:
	rm -rf bin
