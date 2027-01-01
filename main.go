// Binary `plugin-desktop-shell` (`official.desktop-shell`) operates in two modes:
//  1. Standalone Frameless Desktop Mode (when `VTL_INTERNAL_TOKEN` is unset or `--open-window`/`--route`/`--wake-only`/`--standalone-url` is passed):
//     walks up from its own executable (or `--root`) to portable `<Root>`, reverse-wakes `<Root>/vantaloom start --silent`,
//     and hosts the v3 workbench inside a native Wails v2 frameless window (no system tray; tray is owned by official.system-tray).
//  2. Supervised Plugin Mode (under `plugin.Run`): auto-generates the portable desktop launcher in `<Root>` and serves
//     desktop-shell status & native window launch APIs.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"vantaloom.dev/sdk/go/plugin"
	"vantaloom.dev/sdk/go/proc"
)

func resolvePortableRootFromPath(start string) string {
	binName := "vantaloom"
	if runtime.GOOS == "windows" {
		binName = "vantaloom.exe"
	}
	cur := filepath.Clean(start)
	if st, err := os.Stat(cur); err == nil && !st.IsDir() {
		cur = filepath.Dir(cur)
	}
	for i := 0; i < 8; i++ {
		if _, err := os.Stat(filepath.Join(cur, binName)); err == nil {
			return cur
		}
		if _, err := os.Stat(filepath.Join(cur, "kernel", "node-identity.json")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return cur
}

func normalizeLoopbackDialHost(h string) string {
	trimmed := strings.TrimSpace(h)
	trimmed = strings.Trim(trimmed, "[]")
	if trimmed == "" || trimmed == "0.0.0.0" || trimmed == "::" {
		return "127.0.0.1"
	}
	return trimmed
}

func formatHTTPBaseURL(host string, port int) string {
	h := normalizeLoopbackDialHost(host)
	if strings.Contains(h, ":") {
		return "http://[" + h + "]:" + strconv.Itoa(port)
	}
	return "http://" + h + ":" + strconv.Itoa(port)
}

func resolveLocalWorkbenchURL(rootDir string) string {
	if raw, err := os.ReadFile(filepath.Join(rootDir, "kernel", "daemon.lock")); err == nil {
		var lk struct {
			ListenAddr string `json:"listenAddr"`
		}
		if json.Unmarshal(raw, &lk) == nil && strings.TrimSpace(lk.ListenAddr) != "" {
			if h, pStr, sErr := net.SplitHostPort(strings.TrimSpace(lk.ListenAddr)); sErr == nil {
				if p, pErr := strconv.Atoi(pStr); pErr == nil && p > 0 && p <= 65535 {
					cand := formatHTTPBaseURL(h, p)
					if probeKernelHealthy(cand) {
						return cand
					}
				}
			}
		}
	}

	host := "127.0.0.1"
	port := 8790
	if raw, err := os.ReadFile(filepath.Join(rootDir, "kernel", "network.json")); err == nil {
		var cfg struct {
			ListenHost string `json:"listenHost"`
			ListenPort int    `json:"listenPort"`
			LegacyHost string `json:"host"`
			LegacyPort int    `json:"port"`
		}
		if json.Unmarshal(raw, &cfg) == nil {
			if cfg.ListenPort > 0 && cfg.ListenPort <= 65535 {
				port = cfg.ListenPort
			} else if cfg.LegacyPort > 0 && cfg.LegacyPort <= 65535 {
				port = cfg.LegacyPort
			}
			if strings.TrimSpace(cfg.ListenHost) != "" {
				host = cfg.ListenHost
			} else if strings.TrimSpace(cfg.LegacyHost) != "" {
				host = cfg.LegacyHost
			}
		}
	}
	return formatHTTPBaseURL(host, port)
}

func probeKernelHealthy(baseURL string) bool {
	client := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get(strings.TrimRight(baseURL, "/") + "/healthz")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func ensureKernelAwake(rootDir string) (url string, woke bool, err error) {
	url = resolveLocalWorkbenchURL(rootDir)
	if probeKernelHealthy(url) {
		return url, false, nil
	}
	binName := "vantaloom"
	if runtime.GOOS == "windows" {
		binName = "vantaloom.exe"
	}
	kernelExe := filepath.Join(rootDir, binName)
	if _, statErr := os.Stat(kernelExe); statErr != nil {
		return url, false, fmt.Errorf("未在 %s 找到便携内核可执行文件", kernelExe)
	}
	var output bytes.Buffer
	// The start command launches a detached daemon that outlives this window.
	cmd, runErr := proc.Start(context.Background(), proc.Spec{
		Path: kernelExe, Args: []string{"start", "--silent"}, Dir: rootDir, Env: cleanEnvForChild(),
		Stdout: &output, Stderr: &output, AllowBreakaway: true,
	})
	if runErr == nil {
		runErr = cmd.Wait()
	}
	if runErr != nil {
		if !probeKernelHealthy(resolveLocalWorkbenchURL(rootDir)) {
			return url, false, fmt.Errorf("反向唤醒内核失败: %v (%s)", runErr, strings.TrimSpace(output.String()))
		}
	}

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		url = resolveLocalWorkbenchURL(rootDir)
		if probeKernelHealthy(url) {
			return url, true, nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return url, false, fmt.Errorf("等待内核 %s/healthz 就绪超时", url)
}

func cleanEnvForChild() []string {
	out := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "VTL_INTERNAL_TOKEN=") || strings.HasPrefix(kv, "VTL_PLUGIN_ID=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func spawnNativeDesktopWindow(selfExe, rootDir, route string) error {
	args := []string{"--open-window"}
	if strings.TrimSpace(rootDir) != "" {
		args = append(args, "--root", rootDir)
	}
	if strings.TrimSpace(route) != "" {
		validated, err := validateSubWindowRoute(route)
		if err != nil {
			return err
		}
		args = append(args, "--route", validated)
	}
	_, err := proc.StartDetached(proc.Spec{
		Path: selfExe, Args: args, Dir: filepath.Dir(selfExe), Env: cleanEnvForChild(), ShowWindow: true,
	})
	return err
}

func writePortableDesktopLauncher(rootDir, selfExe string) (string, error) {
	platDir := runtime.GOOS + "-" + runtime.GOARCH
	relExe, err := filepath.Rel(rootDir, selfExe)
	if err != nil || strings.HasPrefix(relExe, "..") {
		relExe = selfExe
	}
	if runtime.GOOS == "windows" {
		launcher := filepath.Join(rootDir, "Vantaloom-Desktop.cmd")
		winRel := filepath.FromSlash(relExe)
		script := "@echo off\r\n" +
			"setlocal\r\n" +
			"cd /d \"%~dp0\"\r\n" +
			"set \"SHELL_EXE=%~dp0" + winRel + "\"\r\n" +
			"if exist \"%SHELL_EXE%\" (\r\n" +
			"  start \"\" \"%SHELL_EXE%\" --open-window %*\r\n" +
			"  exit /b 0\r\n" +
			")\r\n" +
			"for /d %%D in (\"%~dp0runtime\\store\\official.desktop-shell\\*\") do (\r\n" +
			"  if exist \"%%~fD\\bin\\" + platDir + "\\plugin.exe\" set \"SHELL_EXE=%%~fD\\bin\\" + platDir + "\\plugin.exe\"\r\n" +
			")\r\n" +
			"if exist \"%SHELL_EXE%\" start \"\" \"%SHELL_EXE%\" --open-window %*\r\n"
		return launcher, os.WriteFile(launcher, []byte(script), 0o755)
	}
	launcher := filepath.Join(rootDir, "vantaloom-desktop")
	unixRel := filepath.ToSlash(relExe)
	script := "#!/usr/bin/env sh\n" +
		"ROOT=\"$(CDPATH= cd -- \"$(dirname -- \"$0\")\" && pwd)\"\n" +
		"SHELL_EXE=\"$ROOT/" + unixRel + "\"\n" +
		"if [ ! -x \"$SHELL_EXE\" ]; then\n" +
		"  for cand in \"$ROOT\"/runtime/store/official.desktop-shell/*/bin/" + platDir + "/plugin; do\n" +
		"    [ -x \"$cand\" ] && SHELL_EXE=\"$cand\"\n" +
		"  done\n" +
		"fi\n" +
		"exec \"$SHELL_EXE\" --open-window \"$@\"\n"
	return launcher, os.WriteFile(launcher, []byte(script), 0o755)
}

type standaloneOpts struct {
	standalone    bool
	wakeOnly      bool
	standaloneURL string
	explicitRoot  string
	route         string
}

func parseStandaloneFlags(args []string) standaloneOpts {
	var o standaloneOpts
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "--wake-only":
			o.standalone = true
			o.wakeOnly = true
		case arg == "--open-window":
			o.standalone = true
		case arg == "--standalone-url" && i+1 < len(args):
			o.standalone = true
			o.standaloneURL = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(arg, "--standalone-url="):
			o.standalone = true
			o.standaloneURL = strings.TrimSpace(strings.TrimPrefix(arg, "--standalone-url="))
		case arg == "--route" && i+1 < len(args):
			o.standalone = true
			o.route = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(arg, "--route="):
			o.standalone = true
			o.route = strings.TrimSpace(strings.TrimPrefix(arg, "--route="))
		case arg == "--root" && i+1 < len(args):
			o.explicitRoot = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(arg, "--root="):
			o.explicitRoot = strings.TrimSpace(strings.TrimPrefix(arg, "--root="))
		}
	}
	return o
}

func runStandaloneLaunch(opts standaloneOpts) int {
	selfExe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve executable failed: %v\n", err)
		return 1
	}
	rootDir := strings.TrimSpace(opts.explicitRoot)
	if rootDir == "" {
		rootDir = resolvePortableRootFromPath(selfExe)
	} else {
		rootDir = filepath.Clean(rootDir)
	}

	if opts.wakeOnly {
		url, woke, wakeErr := ensureKernelAwake(rootDir)
		if wakeErr != nil {
			out, _ := json.Marshal(map[string]any{"ok": false, "error": wakeErr.Error(), "rootDir": rootDir})
			fmt.Fprintln(os.Stderr, string(out))
			return 1
		}
		if opts.standaloneURL != "" {
			url = opts.standaloneURL
		}
		out, _ := json.Marshal(map[string]any{
			"ok":         true,
			"wokeDaemon": woke,
			"url":        url,
			"rootDir":    rootDir,
		})
		fmt.Println(string(out))
		return 0
	}

	if err := runWailsWindow(rootDir, opts.standaloneURL, opts.route); err != nil {
		fmt.Fprintf(os.Stderr, "desktop window failed: %v\n", err)
		return 1
	}
	return 0
}

func main() {
	opts := parseStandaloneFlags(os.Args[1:])
	if opts.standalone || strings.TrimSpace(os.Getenv("VTL_INTERNAL_TOKEN")) == "" {
		os.Exit(runStandaloneLaunch(opts))
	}

	plugin.Run("official.desktop-shell", func(env plugin.RuntimeEnv, _ *plugin.Scope, mux *http.ServeMux) error {
		selfExe, _ := os.Executable()
		rootDir := resolvePortableRootFromPath(env.DataDir)
		launcherPath, _ := writePortableDesktopLauncher(rootDir, selfExe)

		mux.HandleFunc("GET /official.desktop-shell/api/status", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":           true,
				"engine":       "Wails v2 原生无边框窗口",
				"engineBinary": selfExe,
				"frameless":    true,
				"trayIncluded": false,
				"rootDir":      rootDir,
				"launcherPath": launcherPath,
				"workbenchUrl": resolveLocalWorkbenchURL(rootDir),
			})
		})

		mux.HandleFunc("POST /official.desktop-shell/api/launch", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Route string `json:"route"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			err := spawnNativeDesktopWindow(selfExe, rootDir, body.Route)
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"engine": "Wails v2 原生无边框窗口",
				"url":    resolveLocalWorkbenchURL(rootDir),
			})
		})

		mux.HandleFunc("POST /official.desktop-shell/api/create-launcher", func(w http.ResponseWriter, _ *http.Request) {
			lp, err := writePortableDesktopLauncher(rootDir, selfExe)
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
				return
			}
			launcherPath = lp
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "launcherPath": lp})
		})

		return nil
	})
}
