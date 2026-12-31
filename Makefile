VERSION ?= 1.0.2
LDFLAGS := -s -w -X main.Version=$(VERSION)
LINUX_TAGS ?= webkit2_41

.PHONY: test dev build-linux build-windows build-macos build-web-all release clean

test:
	go test -v ./...

dev:
	wails dev -tags $(LINUX_TAGS)

build-linux:
	wails build -tags $(LINUX_TAGS) -ldflags "$(LDFLAGS)" -o open-scantool-linux-amd64

build-windows:
	wails build -platform windows/amd64 -ldflags "$(LDFLAGS)" -o open-scantool-windows-amd64.exe

build-macos:
	wails build -platform darwin/universal -ldflags "$(LDFLAGS)"

release:
	VERSION=$(VERSION) ./scripts/build-release.sh

clean:
	rm -rf build/bin dist
