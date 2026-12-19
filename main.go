// Binary `plugin-desktop-shell` (`official.desktop-shell`) operates in two modes:
//  1. Standalone Cold-Launch Mode (when `VTL_INTERNAL_TOKEN` is unset or `--open-window`/`--wake-only`/`--standalone-url` is passed):
//     walks up from its own executable (or `--root`) to portable `<Root>`, probes `/healthz`, reverse-wakes `<Root>/vantaloom start --silent`
//     (bringing up the Kernel and all `wakeOnBoot` plugins), waits for readiness, and opens a frameless native app window.
//  2. Supervised Plugin Mode (under `plugin.Run`): auto-generates the portable desktop launcher in `<Root>` and serves
//     desktop-shell status & window-open APIs.
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"vantaloom.dev/sdk/go/plugin"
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
	// 1. Prefer live `kernel/daemon.lock` if present so runtime hot-rebinds or explicit `--addr` flags are honored immediately.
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

	// 2. Read canonical `kernel/network.json` (`listenHost` / `listenPort`), supporting legacy `host`/`port` keys if present.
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
		return url, false, fmt.Errorf("portable kernel executable not found at %s", kernelExe)
	}
	cmd := exec.Command(kernelExe, "start", "--silent")
	cmd.Dir = rootDir
	cmd.Env = cleanEnvForChild()
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		if !probeKernelHealthy(resolveLocalWorkbenchURL(rootDir)) {
			return url, false, fmt.Errorf("reverse-wake vantaloom failed: %v (%s)", runErr, strings.TrimSpace(string(out)))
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
	return url, false, fmt.Errorf("timed out waiting for kernel /healthz at %s", url)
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

func detectAppModeBrowser() (engineName, exePath string) {
	switch runtime.GOOS {
	case "windows":
		candidates := []struct{ name, path string }{
			{"Edge WebView App", filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe")},
			{"Edge WebView App", filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe")},
			{"Chrome App", filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe")},
			{"Chrome App", filepath.Join(os.Getenv("LOCALAPPDATA"), "Google", "Chrome", "Application", "chrome.exe")},
		}
		for _, c := range candidates {
			if st, err := os.Stat(c.path); err == nil && !st.IsDir() {
				return c.name, c.path
			}
		}
	case "darwin":
		candidates := []struct{ name, path string }{
			{"Google Chrome App", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"},
			{"Microsoft Edge App", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"},
			{"Brave App", "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser"},
		}
		for _, c := range candidates {
			if st, err := os.Stat(c.path); err == nil && !st.IsDir() {
				return c.name, c.path
			}
		}
	default:
		for _, bin := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "microsoft-edge"} {
			if p, err := exec.LookPath(bin); err == nil && p != "" {
				return bin + " --app", p
			}
		}
	}
	return "System Default Browser", ""
}

func openFramelessWindow(rootDir, url string) (string, error) {
	profileDir := filepath.Join(rootDir, "runtime", "desktop-shell-profile")
	_ = os.MkdirAll(profileDir, 0o755)

	engine, bin := detectAppModeBrowser()
	if bin != "" {
		cmd := exec.Command(
			bin,
			"--app="+url,
			"--user-data-dir="+profileDir,
			"--no-first-run",
			"--no-default-browser-check",
		)
		cmd.Env = cleanEnvForChild()
		if err := cmd.Start(); err == nil {
			return engine, nil
		}
	}

	var fallback *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		fallback = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		fallback = exec.Command("open", url)
	default:
		fallback = exec.Command("xdg-open", url)
	}
	fallback.Env = cleanEnvForChild()
	if err := fallback.Start(); err != nil {
		return engine, err
	}
	return "System Default Browser", nil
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
		// Prune-resilient: try current relative store binary first; if pruned after multiple updates, dynamically pick the newest installed store version.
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

	url, woke, err := ensureKernelAwake(rootDir)
	if err != nil {
		out, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error(), "rootDir": rootDir})
		fmt.Fprintln(os.Stderr, string(out))
		return 1
	}
	if opts.standaloneURL != "" {
		url = opts.standaloneURL
	}
	if opts.wakeOnly {
		out, _ := json.Marshal(map[string]any{
			"ok":         true,
			"wokeDaemon": woke,
			"url":        url,
			"rootDir":    rootDir,
		})
		fmt.Println(string(out))
		return 0
	}
	engine, openErr := openFramelessWindow(rootDir, url)
	if openErr != nil {
		fmt.Fprintf(os.Stderr, "open window failed: %v\n", openErr)
		return 1
	}
	out, _ := json.Marshal(map[string]any{
		"ok":         true,
		"wokeDaemon": woke,
		"engine":     engine,
		"url":        url,
		"rootDir":    rootDir,
	})
	fmt.Println(string(out))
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
			engine, bin := detectAppModeBrowser()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":           true,
				"engine":       engine,
				"engineBinary": bin,
				"rootDir":      rootDir,
				"launcherPath": launcherPath,
				"workbenchUrl": resolveLocalWorkbenchURL(rootDir),
			})
		})

		mux.HandleFunc("POST /official.desktop-shell/api/launch", func(w http.ResponseWriter, _ *http.Request) {
			url := resolveLocalWorkbenchURL(rootDir)
			engine, err := openFramelessWindow(rootDir, url)
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "engine": engine, "url": url})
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
