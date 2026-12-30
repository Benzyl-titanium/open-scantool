package upgrader

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// FirmwareFile describes an upgrade script or firmware package in the local firmware directory.
type FirmwareFile struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	ModTime    string `json:"modTime"`
	Kind       string `json:"kind"`       // "script" (comUpgrade), "package" (*.tar.bz2), "other"
	Prefix     string `json:"prefix"`     // e.g. "bfzd", "xhht"
	TypeCode   string `json:"typeCode"`   // e.g. "1111"
	VersionTag string `json:"versionTag"` // e.g. "20240419145152"
}

// DownloadEvent reports live HTTP transfer progress to terminals.
type DownloadEvent struct {
	ClientIP   string  `json:"clientIP"`
	FileName   string  `json:"fileName"`
	BytesSent  int64   `json:"bytesSent"`
	TotalBytes int64   `json:"totalBytes"`
	Percent    float64 `json:"percent"`
	Done       bool    `json:"done"`
	Error      string  `json:"error,omitempty"`
	UpdatedAt  string  `json:"updatedAt"`
}

// Server serves local firmware packages over HTTP (default :6900) for LAN and cross-subnet upgrades.
type Server struct {
	mu                sync.RWMutex
	dir               string
	port              int
	rewriteScriptPort bool
	srv               *http.Server
	ln                net.Listener
	running           bool
	onDownload        func(DownloadEvent)
	onLog             func(level, msg string)
}

func NewServer(dir string, port int, rewriteScriptPort bool, onDownload func(DownloadEvent), onLog func(string, string)) *Server {
	if port <= 0 {
		port = 6900
	}
	return &Server{
		dir:               dir,
		port:              port,
		rewriteScriptPort: rewriteScriptPort,
		onDownload:        onDownload,
		onLog:             onLog,
	}
}

func (s *Server) log(level, format string, args ...any) {
	if s.onLog != nil {
		s.onLog(level, fmt.Sprintf(format, args...))
	}
}

func (s *Server) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	if s.dir != "" {
		_ = os.MkdirAll(s.dir, 0o755)
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", s.port))
	if err != nil {
		return fmt.Errorf("启动本地 HTTP 升级服务（端口 %d）失败: %w", s.port, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleDownload)
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.ln = ln
	s.srv = srv
	s.running = true

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.log("error", "HTTP 升级服务异常退出: %v", err)
		}
	}()
	s.log("info", "本地 HTTP 升级服务已启动，监听 0.0.0.0:%d，目录: %s", s.port, s.dir)
	return nil
}

func (s *Server) Stop() {
	s.mu.Lock()
	srv := s.srv
	s.srv = nil
	s.ln = nil
	s.running = false
	s.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

func (s *Server) Configure(dir string, port int, rewriteScriptPort bool) error {
	s.mu.RLock()
	needRestart := s.running && (s.port != port)
	wasRunning := s.running
	s.mu.RUnlock()

	if needRestart {
		s.Stop()
	}
	s.mu.Lock()
	s.dir = dir
	if port > 0 {
		s.port = port
	}
	s.rewriteScriptPort = rewriteScriptPort
	s.mu.Unlock()

	if wasRunning && needRestart {
		return s.Start()
	}
	return nil
}

func (s *Server) Status() (bool, int, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running, s.port, s.dir
}

// ListFiles scans the firmware directory and categorizes scripts & firmware packages.
func (s *Server) ListFiles() ([]FirmwareFile, error) {
	s.mu.RLock()
	dir := s.dir
	s.mu.RUnlock()

	if dir == "" {
		return []FirmwareFile{}, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []FirmwareFile{}, nil
		}
		return nil, err
	}

	prefixToType := map[string]string{
		"bfzd": "1111",
		"bgmb": "2222",
		"xfbj": "3333",
		"xhht": "4444",
		"cbjz": "5555",
		"zbqh": "6666",
		"ykdb": "7777",
	}

	var files []FirmwareFile
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		name := entry.Name()
		lower := strings.ToLower(name)
		ff := FirmwareFile{
			Name:    name,
			Size:    info.Size(),
			ModTime: info.ModTime().Format("2006-01-02 15:04:05"),
			Kind:    "other",
		}
		if name == "comUpgrade" || strings.HasPrefix(lower, "comupgrade") {
			ff.Kind = "script"
		} else if strings.HasSuffix(lower, ".tar.bz2") || strings.HasSuffix(lower, ".tar.gz") {
			ff.Kind = "package"
			parts := strings.Split(name, ".")
			if len(parts) >= 2 {
				ff.Prefix = strings.ToLower(parts[0])
				ff.TypeCode = prefixToType[ff.Prefix]
				if len(parts) >= 3 {
					ff.VersionTag = parts[1]
				}
			}
		}
		files = append(files, ff)
	}

	sort.Slice(files, func(i, j int) bool {
		if files[i].Kind != files[j].Kind {
			order := map[string]int{"script": 0, "package": 1, "other": 2}
			return order[files[i].Kind] < order[files[j].Kind]
		}
		return files[i].Name > files[j].Name
	})
	return files, nil
}

// ImportFile copies an external file into the firmware directory.
func (s *Server) ImportFile(srcPath string) (string, error) {
	s.mu.RLock()
	dir := s.dir
	s.mu.RUnlock()
	if dir == "" {
		return "", fmt.Errorf("未配置固件目录")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := filepath.Base(srcPath)
	dstPath := filepath.Join(dir, base)
	if absSrc, err1 := filepath.Abs(srcPath); err1 == nil {
		if absDst, err2 := filepath.Abs(dstPath); err2 == nil && absSrc == absDst {
			return base, nil
		}
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.Create(dstPath)
	if err != nil {
		return "", err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return "", err
	}
	return base, nil
}

// SaveUploadedFile writes raw file bytes (e.g. from Web UI upload) into the firmware directory.
func (s *Server) SaveUploadedFile(fileName string, r io.Reader) (string, error) {
	s.mu.RLock()
	dir := s.dir
	s.mu.RUnlock()
	if dir == "" {
		return "", fmt.Errorf("未配置固件目录")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	safeName := filepath.Base(strings.TrimSpace(fileName))
	if safeName == "" || safeName == "." || safeName == ".." {
		return "", fmt.Errorf("无效文件名")
	}
	dstPath := filepath.Join(dir, safeName)
	out, err := os.Create(dstPath)
	if err != nil {
		return "", err
	}
	defer out.Close()
	if _, err := io.Copy(out, r); err != nil {
		return "", err
	}
	return safeName, nil
}

// DeleteFile removes a file from the firmware directory.
func (s *Server) DeleteFile(fileName string) error {
	s.mu.RLock()
	dir := s.dir
	s.mu.RUnlock()
	safe := filepath.Base(strings.TrimSpace(fileName))
	if safe == "" || safe == "." || safe == ".." {
		return fmt.Errorf("无效文件名")
	}
	return os.Remove(filepath.Join(dir, safe))
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	reqName := filepath.Base(strings.TrimPrefix(r.URL.Path, "/"))
	if reqName == "" || reqName == "." || reqName == "/" {
		http.Error(w, "OpenScanTool HTTP Firmware Server", http.StatusOK)
		return
	}

	s.mu.RLock()
	dir := s.dir
	port := s.port
	rewritePort := s.rewriteScriptPort
	s.mu.RUnlock()

	fullPath := filepath.Join(dir, reqName)
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	clientIP := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		clientIP = host
	}

	// If serving `comUpgrade` on a non-6900 port and rewrite is enabled, adapt `var4=6900` on the fly
	// so terminals still download the masterPackage from the active port seamlessly.
	if rewritePort && port != 6900 && reqName == "comUpgrade" && info.Size() < 128*1024 {
		raw, err := os.ReadFile(fullPath)
		if err == nil {
			modified := strings.ReplaceAll(string(raw), "var4=6900", fmt.Sprintf("var4=%d", port))
			b := []byte(modified)
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(b)))
			_, _ = w.Write(b)
			s.emitDownload(DownloadEvent{
				ClientIP:   clientIP,
				FileName:   reqName,
				BytesSent:  int64(len(b)),
				TotalBytes: int64(len(b)),
				Percent:    100,
				Done:       true,
				UpdatedAt:  time.Now().Format("15:04:05"),
			})
			s.log("info", "终端 %s 已下载升级脚本 %s（自动适配端口 %d）", clientIP, reqName, port)
			return
		}
	}

	f, err := os.Open(fullPath)
	if err != nil {
		http.Error(w, "open file failed", http.StatusInternalServerError)
		return
	}
	defer f.Close()

	total := info.Size()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", total))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", reqName))

	s.log("info", "终端 %s 开始下载 %s（%d 字节）", clientIP, reqName, total)
	s.emitDownload(DownloadEvent{
		ClientIP:   clientIP,
		FileName:   reqName,
		BytesSent:  0,
		TotalBytes: total,
		Percent:    0,
		Done:       false,
		UpdatedAt:  time.Now().Format("15:04:05"),
	})

	buf := make([]byte, 32*1024)
	var sent int64
	lastEmit := time.Now()
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			wn, werr := w.Write(buf[:n])
			sent += int64(wn)
			if werr != nil {
				s.emitDownload(DownloadEvent{
					ClientIP:   clientIP,
					FileName:   reqName,
					BytesSent:  sent,
					TotalBytes: total,
					Percent:    pct(sent, total),
					Done:       true,
					Error:      werr.Error(),
					UpdatedAt:  time.Now().Format("15:04:05"),
				})
				s.log("warn", "终端 %s 下载 %s 中断: %v", clientIP, reqName, werr)
				return
			}
			if time.Since(lastEmit) >= 200*time.Millisecond {
				lastEmit = time.Now()
				s.emitDownload(DownloadEvent{
					ClientIP:   clientIP,
					FileName:   reqName,
					BytesSent:  sent,
					TotalBytes: total,
					Percent:    pct(sent, total),
					Done:       false,
					UpdatedAt:  time.Now().Format("15:04:05"),
				})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			s.emitDownload(DownloadEvent{
				ClientIP:   clientIP,
				FileName:   reqName,
				BytesSent:  sent,
				TotalBytes: total,
				Percent:    pct(sent, total),
				Done:       true,
				Error:      rerr.Error(),
				UpdatedAt:  time.Now().Format("15:04:05"),
			})
			return
		}
	}

	s.emitDownload(DownloadEvent{
		ClientIP:   clientIP,
		FileName:   reqName,
		BytesSent:  sent,
		TotalBytes: total,
		Percent:    100,
		Done:       true,
		UpdatedAt:  time.Now().Format("15:04:05"),
	})
	s.log("info", "终端 %s 下载完成: %s", clientIP, reqName)
}

func (s *Server) emitDownload(ev DownloadEvent) {
	if s.onDownload != nil {
		s.onDownload(ev)
	}
}

func pct(sent, total int64) float64 {
	if total <= 0 {
		return 100
	}
	p := float64(sent) * 100.0 / float64(total)
	if p > 100 {
		return 100
	}
	return p
}
