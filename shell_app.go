package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"vantaloom.dev/sdk/go/proc"
)

//go:embed all:frontend/dist
var assetsFS embed.FS

//go:generate go run ./build/windowsicon
//go:embed build/appicon.png
var appIcon []byte

// DesktopApp is the Wails-bound desktop shell controller (no system tray; tray is owned by official.system-tray).
type DesktopApp struct {
	ctx         context.Context
	rootDir     string
	explicitURL string
	route       string
	ctlPort     int
	ctlToken    string
}

func newDesktopApp(rootDir, explicitURL, route string) *DesktopApp {
	return &DesktopApp{
		rootDir:     rootDir,
		explicitURL: strings.TrimSpace(explicitURL),
		route:       route,
	}
}

func (a *DesktopApp) startup(ctx context.Context) {
	a.ctx = ctx
	a.startCtl()
}

func (a *DesktopApp) showWindow() {
	if a.ctx == nil {
		return
	}
	wruntime.WindowUnminimise(a.ctx)
	wruntime.WindowShow(a.ctx)
	focusMainWindow()
}

// Bootstrap wakes the portable v3 kernel if needed and returns the iframe workbench URL with shell control parameters.
func (a *DesktopApp) Bootstrap() (string, error) {
	if a.ctx != nil {
		wruntime.EventsEmit(a.ctx, "vantaloom:boot", map[string]any{
			"phase":   "start",
			"message": "正在连接 Vantaloom 内核…",
		})
	}
	baseURL := a.explicitURL
	if baseURL == "" {
		url, woke, err := ensureKernelAwake(a.rootDir)
		if err != nil {
			return "", err
		}
		baseURL = url
		if woke && a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "vantaloom:boot", map[string]any{
				"phase":   "wait",
				"message": "内核已唤醒，正在打开工作台…",
			})
		}
	}
	return buildIframeURL(baseURL, a.route, a.ctlPort, a.ctlToken), nil
}

// OpenInBrowser opens the workbench URL in the system default browser.
func (a *DesktopApp) OpenInBrowser(rawURL string) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		u = resolveLocalWorkbenchURL(a.rootDir)
	}
	if err := proc.Open(u); err != nil && a.ctx != nil {
		wruntime.LogError(a.ctx, "desktop: cannot open browser")
	}
}

// startCtl starts the per-window loopback control server used by the embedded workbench titlebar.
func (a *DesktopApp) startCtl() {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return
	}
	token := hex.EncodeToString(buf)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return
	}

	mux := http.NewServeMux()
	action := func(path string, fn func()) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			if r.URL.Query().Get("t") != token {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			fn()
			w.WriteHeader(http.StatusNoContent)
		})
	}
	action("/minimise", func() {
		if a.ctx != nil {
			wruntime.WindowMinimise(a.ctx)
		}
	})
	action("/toggle-maximise", func() {
		if a.ctx != nil {
			wruntime.WindowToggleMaximise(a.ctx)
		}
	})
	action("/close", func() {
		if a.ctx != nil {
			wruntime.Quit(a.ctx)
		}
	})
	action("/drag", func() { _ = startNativeDrag() })

	mux.HandleFunc("/resize", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.URL.Query().Get("t") != token {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if err := startNativeResize(r.URL.Query().Get("edge")); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/open-window", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON := func(status int, ok bool, errMsg string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			payload := map[string]any{"ok": ok}
			if errMsg != "" {
				payload["error"] = errMsg
			}
			_ = json.NewEncoder(w).Encode(payload)
		}
		if r.URL.Query().Get("t") != token {
			writeJSON(http.StatusForbidden, false, "口令校验失败")
			return
		}
		if r.Method != http.MethodPost {
			writeJSON(http.StatusMethodNotAllowed, false, "仅支持 POST")
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 8192))
		if err != nil {
			writeJSON(http.StatusBadRequest, false, "读取请求体失败")
			return
		}
		var req struct {
			Route string `json:"route"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			writeJSON(http.StatusBadRequest, false, `请求体必须是 {"route":"…"} 形式的 JSON`)
			return
		}
		if err := spawnSubWindow(a.rootDir, req.Route); err != nil {
			writeJSON(http.StatusBadRequest, false, err.Error())
			return
		}
		writeJSON(http.StatusOK, true, "")
	})

	mux.HandleFunc("/capture", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.URL.Query().Get("t") != token {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		b64, err := captureMainWindow()
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pngBase64": b64})
	})

	a.ctlPort = ln.Addr().(*net.TCPAddr).Port
	a.ctlToken = token
	go func() { _ = http.Serve(ln, mux) }()
}

func runWailsWindow(rootDir, explicitURL, rawRoute string) error {
	// Keep first-party localStorage inside the cross-origin workbench iframe.
	const storageFlag = "--disable-features=ThirdPartyStoragePartitioning"
	if cur := os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"); cur != "" {
		if !strings.Contains(cur, storageFlag) {
			_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", cur+" "+storageFlag)
		}
	} else {
		_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", storageFlag)
	}

	assets, err := fs.Sub(assetsFS, "frontend/dist")
	if err != nil {
		return fmt.Errorf("embed assets: %w", err)
	}

	route := ""
	if strings.TrimSpace(rawRoute) != "" {
		if v, rerr := validateSubWindowRoute(rawRoute); rerr == nil {
			route = v
		}
	}

	title := "Vantaloom"
	width, height := 1200, 820
	if isIDERoute(route) {
		title = "Vantaloom IDE"
		width, height = 1520, 940
	}

	app := newDesktopApp(rootDir, explicitURL, route)
	recovery := newRendererRecovery(rootDir)

	var single *options.SingleInstanceLock
	if route == "" {
		single = &options.SingleInstanceLock{
			UniqueId:               "com.vantaloom.desktop.main",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) { app.showWindow() },
		}
	}

	return wails.Run(&options.App{
		Title:            title,
		Width:            width,
		Height:           height,
		MinWidth:         480,
		MinHeight:        600,
		Frameless:        true,
		Linux:            &linux.Options{Icon: appIcon},
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: backgroundFor(savedTheme()),
		Logger:           recovery,
		OnStartup: func(ctx context.Context) {
			app.startup(ctx)
			recovery.start(ctx, func() { wruntime.WindowReloadApp(ctx) })
		},
		OnShutdown:         func(context.Context) { recovery.stop() },
		SingleInstanceLock: single,
		Bind:               []interface{}{app},
	})
}
