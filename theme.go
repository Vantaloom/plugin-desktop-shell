package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/options"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

var (
	lightBackground = options.RGBA{R: 252, G: 252, B: 252, A: 255}
	darkBackground  = options.RGBA{R: 10, G: 10, B: 10, A: 255}
)

func themeFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "Vantaloom-v3", "desktop-theme")
}

func savedTheme() string {
	if path := themeFile(); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			if t := strings.TrimSpace(string(b)); t == "light" || t == "dark" {
				return t
			}
		}
	}
	if systemPrefersLight() {
		return "light"
	}
	return "dark"
}

func backgroundFor(theme string) *options.RGBA {
	if theme == "light" {
		c := lightBackground
		return &c
	}
	c := darkBackground
	return &c
}

// SetTheme persists the app theme and updates the native Wails window canvas color.
func (a *DesktopApp) SetTheme(theme string) {
	if theme != "light" && theme != "dark" {
		return
	}
	bg := backgroundFor(theme)
	if a.ctx != nil {
		wruntime.WindowSetBackgroundColour(a.ctx, bg.R, bg.G, bg.B, bg.A)
	}
	path := themeFile()
	if path == "" {
		return
	}
	if b, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(b)) == theme {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	_ = os.WriteFile(path, []byte(theme+"\n"), 0o644)
}
