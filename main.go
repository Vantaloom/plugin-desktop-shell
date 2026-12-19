// Binary `plugin-desktop-shell` (`official.desktop-shell`) operates in two modes:
//  1. Standalone Cold-Launch Mode (when `VTL_INTERNAL_TOKEN` is unset or `--open-window`/`--wake-only` is passed):
//     walks up from its own executable to portable `<Root>`, probes `/healthz`, reverse-wakes `<Root>/vantaloom start --silent`
//     (bringing up the Kernel and all `wakeOnBoot` plugins), waits for readiness, and opens a frameless native app window.
//  2. Supervised Plugin Mode (under `plugin.Run`): auto-generates the portable desktop launcher in `<Root>` and serves
//     desktop-shell status & window-open APIs.
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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

func resolveLocalWorkbenchURL(rootDir string) string {
	host := "127.0.0.1"
	port := 8790
	if raw, err := os.ReadFile(filepath.Join(rootDir, "kernel", "network.json")); err == nil {
		var cfg struct {
			Host string `json:"host"`
			Port int    `json:"port"`
		}
		if json.Unmarshal(raw, &cfg) == nil {
			if cfg.Port > 0 && cfg.Port <= 65535 {
				port = cfg.Port
			}
			h := strings.TrimSpace(cfg.Host)
			if h != "" && h != "0.0.0.0" && h != "::" && h != "[::]" {
				host = h
			}
		}
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "http://[" + host + "]:" + strconv.Itoa(port)
	}
	return "http://" + host + ":" + strconv.Itoa(port)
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
		if !probeKernelHealthy(url) {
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
	relExe, err := filepath.Rel(rootDir, selfExe)
	if err != nil || strings.HasPrefix(relExe, "..") {
		relExe = selfExe
	}
	if runtime.GOOS == "windows" {
		launcher := filepath.Join(rootDir, "Vantaloom-Desktop.cmd")
		winRel := filepath.FromSlash(relExe)
		script := "@echo off\r\nsetlocal\r\ncd /d \"%~dp0\"\r\nstart \"\" \"%~dp0" + winRel + "\" --open-window\r\n"
		return launcher, os.WriteFile(launcher, []byte(script), 0o755)
	}
	launcher := filepath.Join(rootDir, "vantaloom-desktop")
	unixRel := filepath.ToSlash(relExe)
	script := "#!/usr/bin/env sh\nROOT=\"$(CDPATH= cd -- \"$(dirname -- \"$0\")\" && pwd)\"\nexec \"$ROOT/" + unixRel + "\" --open-window \"$@\"\n"
	return launcher, os.WriteFile(launcher, []byte(script), 0o755)
}

func runStandaloneLaunch(wakeOnly bool) int {
	selfExe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve executable failed: %v\n", err)
		return 1
	}
	rootDir := resolvePortableRootFromPath(selfExe)
	url, woke, err := ensureKernelAwake(rootDir)
	if err != nil {
		out, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error(), "rootDir": rootDir})
		fmt.Fprintln(os.Stderr, string(out))
		return 1
	}
	if wakeOnly {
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
	wakeOnly := slices.Contains(os.Args[1:], "--wake-only")
	openWin := slices.Contains(os.Args[1:], "--open-window")
	if wakeOnly || openWin || strings.TrimSpace(os.Getenv("VTL_INTERNAL_TOKEN")) == "" {
		os.Exit(runStandaloneLaunch(wakeOnly))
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
