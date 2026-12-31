package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/Benzyl-titanium/open-scantool/frontend"
	"github.com/Benzyl-titanium/open-scantool/internal/config"
	"github.com/Benzyl-titanium/open-scantool/internal/protocol"
	"github.com/Benzyl-titanium/open-scantool/internal/service"
)

var Version = "1.2.0"

func main() {
	listenAddr := flag.String("listen", "127.0.0.1:19527", "Web UI HTTP 监听地址")
	openBrowser := flag.Bool("open", true, "启动后自动打开系统默认浏览器")
	configPath := flag.String("config", "", "自定义配置文件路径")
	cliScan := flag.String("scan", "", "纯命令行扫描模式：'lan'、'all' 或自定义网段（如 192.168.10.0/24）")
	cliJSON := flag.Bool("json", false, "命令行扫描以 JSON 格式输出")
	flag.Parse()

	svc := service.New(*configPath)
	if err := svc.Start(); err != nil {
		log.Fatalf("启动失败: %v", err)
	}
	defer svc.Shutdown()

	if strings.TrimSpace(*cliScan) != "" {
		runCLIScan(svc, strings.TrimSpace(*cliScan), *cliJSON)
		return
	}

	mux := http.NewServeMux()
	registerAPI(mux, svc)

	distFS, err := fs.Sub(frontend.Assets, "dist")
	if err != nil {
		log.Fatalf("加载嵌入前端失败: %v", err)
	}
	fileServer := http.FileServer(http.FS(distFS))
	mux.Handle("/", fileServer)

	srv := &http.Server{
		Addr:              *listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	url := "http://" + *listenAddr
	if strings.HasPrefix(*listenAddr, ":") {
		url = "http://127.0.0.1" + *listenAddr
	}
	log.Printf("OpenScanTool Web/CLI (%s) 已启动，请访问: %s", Version, url)

	if *openBrowser {
		go func() {
			time.Sleep(300 * time.Millisecond)
			openURL(url)
		}()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("HTTP 服务失败: %v", err)
	}
}

func runCLIScan(svc *service.Service, target string, asJSON bool) {
	ctx := context.Background()
	var err error
	switch strings.ToLower(target) {
	case "lan", "all", "subnets":
		err = svc.StartScan(ctx, strings.ToLower(target), true)
	default:
		err = svc.ScanCustomExpr(ctx, target, 0, true)
	}
	if err != nil {
		log.Fatalf("扫描失败: %v", err)
	}
	devs := svc.Devices()
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(devs)
		return
	}
	fmt.Printf("共发现 %d 台设备:\n", len(devs))
	fmt.Printf("%-16s %-18s %-12s %-18s %-16s %s\n", "IP", "MAC/ID", "编号", "类型", "版本", "来源")
	for _, d := range devs {
		fmt.Printf("%-16s %-18s %-12s %-18s %-16s %s\n",
			d.EffectiveIP(), d.ID, d.Name, d.TypeLabel, d.Version, d.SubnetTag)
	}
}

func registerAPI(mux *http.ServeMux, svc *service.Service) {
	writeJSON := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	writeErr := func(w http.ResponseWriter, status int, err error) {
		writeJSON(w, status, map[string]string{"error": err.Error()})
	}

	mux.HandleFunc("/api/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"name":       "OpenScanTool",
			"version":    Version,
			"mode":       "web",
			"configPath": svc.ConfigPath(),
			"dataDir":    svc.DataDir(),
			"l2Mode":     svc.L2DiscoveryMode(),
			"reboot4g":   protocol.Reboot4GCommand,
		})
	})

	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		ch := make(chan service.Event, 64)
		unsub := svc.Subscribe(func(ev service.Event) {
			select {
			case ch <- ev:
			default:
			}
		})
		defer unsub()

		_, _ = fmt.Fprintf(w, "event: ping\ndata: ok\n\n")
		flusher.Flush()

		for {
			select {
			case <-r.Context().Done():
				return
			case ev := <-ch:
				b, err := json.Marshal(ev.Data)
				if err != nil {
					continue
				}
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b)
				flusher.Flush()
			}
		}
	})

	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, svc.GetConfig())
		case http.MethodPost, http.MethodPut:
			var cfg config.AppConfig
			if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			if err := svc.SaveConfig(cfg); err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusOK, svc.GetConfig())
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/interfaces", func(w http.ResponseWriter, r *http.Request) {
		list, err := svc.ListInterfaces()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	})

	mux.HandleFunc("/api/subnet/validate", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Expr string `json:"expr"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		count, err := svc.ValidateSubnetExpr(body.Expr)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"count": count})
	})

	mux.HandleFunc("/api/detect-server-ip", func(w http.ResponseWriter, r *http.Request) {
		targetIP := r.URL.Query().Get("targetIP")
		writeJSON(w, http.StatusOK, map[string]string{"ip": svc.DetectServerIP(targetIP)})
	})

	mux.HandleFunc("/api/devices", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			if id := strings.TrimSpace(r.URL.Query().Get("id")); id != "" {
				removed := svc.RemoveDevice(id)
				writeJSON(w, http.StatusOK, map[string]bool{"ok": removed})
				return
			}
			svc.ClearDevices()
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		writeJSON(w, http.StatusOK, svc.Devices())
	})

	mux.HandleFunc("/api/scan/progress", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, svc.ScanProgress())
	})

	mux.HandleFunc("/api/scan/start", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Mode        string `json:"mode"`
			Expr        string `json:"expr"`
			Port        int    `json:"port"`
			ClearBefore bool   `json:"clearBefore"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(body.Expr) != "" {
			if _, err := svc.ValidateSubnetExpr(body.Expr); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			go func() {
				_ = svc.ScanCustomExpr(context.Background(), body.Expr, body.Port, body.ClearBefore)
			}()
		} else {
			if body.Mode == "" {
				body.Mode = "all"
			}
			go func() {
				_ = svc.StartScan(context.Background(), body.Mode, body.ClearBefore)
			}()
		}
		writeJSON(w, http.StatusOK, map[string]bool{"started": true})
	})

	mux.HandleFunc("/api/scan/stop", func(w http.ResponseWriter, r *http.Request) {
		svc.StopScan()
		writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
	})

	mux.HandleFunc("/api/modify", func(w http.ResponseWriter, r *http.Request) {
		var req service.BatchModifyRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		res, err := svc.BatchModify(r.Context(), req)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("/api/firmware", func(w http.ResponseWriter, r *http.Request) {
		st, err := svc.GetFirmwareStatus()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	})

	mux.HandleFunc("/api/firmware/upload", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(256 << 20); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		files := r.MultipartForm.File["files"]
		var saved []string
		for _, fh := range files {
			f, err := fh.Open()
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			name, err := svc.SaveUploadedFirmware(fh.Filename, f)
			f.Close()
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			saved = append(saved, name)
		}
		writeJSON(w, http.StatusOK, map[string]any{"files": saved})
	})

	mux.HandleFunc("/api/firmware/delete", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := svc.DeleteFirmwareFile(body.Name); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/upgrade/start", func(w http.ResponseWriter, r *http.Request) {
		var req service.UpgradeStartRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		tasks, err := svc.StartUpgrade(req)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, tasks)
	})

	mux.HandleFunc("/api/upgrade/tasks", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			svc.ClearUpgradeTasks()
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		writeJSON(w, http.StatusOK, svc.GetUpgradeTasks())
	})

	mux.HandleFunc("/api/exec", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Devices    []service.DeviceRef `json:"devices"`
			CmdLine    string              `json:"cmdLine"`
			TimeoutSec int                 `json:"timeoutSec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		res, err := svc.ExecCommandBatch(r.Context(), body.Devices, body.CmdLine, body.TimeoutSec)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("/api/logs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			svc.ClearLogs()
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		writeJSON(w, http.StatusOK, svc.Logs())
	})
}

func openURL(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return
	}
	_ = cmd.Start()
}
