.PHONY: all build-master build-client test fmt clean

BIN_DIR := bin

all: build-master build-client

# 在 macOS 或 Windows 上交叉编译 Windows 11 Master（纯 Go + Win32 syscall，无需 CGO）
build-master:
	@mkdir -p $(BIN_DIR)
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o $(BIN_DIR)/minikvm-master.exe ./cmd/master

# 在 macOS 上编译 macOS Client（需要 CGO 调用 CoreGraphics / IOKit / AppKit）
build-client:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=1 go build -trimpath -o $(BIN_DIR)/minikvm-client ./cmd/client

test:
	go test -v ./...

fmt:
	gofmt -s -w .

clean:
	rm -rf $(BIN_DIR)
