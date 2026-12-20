package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// validateSubWindowRoute only permits same-origin relative paths starting with "/".
func validateSubWindowRoute(raw string) (string, error) {
	route := strings.TrimSpace(raw)
	if route == "" {
		return "", errors.New("route 不能为空")
	}
	if len(route) > 2048 {
		return "", errors.New("route 过长（上限 2048 字符）")
	}
	for _, r := range route {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("route 不允许包含控制字符或换行")
		}
	}
	if strings.Contains(route, "\\") {
		return "", errors.New("route 不允许包含反斜杠")
	}
	if !strings.HasPrefix(route, "/") {
		return "", errors.New("route 必须是以 / 开头的站内相对路径")
	}
	if strings.HasPrefix(route, "//") {
		return "", errors.New("route 不允许以 // 开头")
	}
	if strings.Contains(route, "://") {
		return "", errors.New("route 不允许携带协议或主机")
	}
	u, err := url.Parse(route)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.User != nil {
		return "", errors.New("route 解析失败或携带了协议/主机")
	}
	return route, nil
}

func isIDERoute(route string) bool {
	return route == "/ide" ||
		strings.HasPrefix(route, "/ide/") ||
		strings.HasPrefix(route, "/ide?")
}

func spawnSubWindow(rootDir, route string) error {
	validated, err := validateSubWindowRoute(route)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位可执行文件失败: %v", err)
	}
	args := []string{"--open-window", "--route", validated}
	if strings.TrimSpace(rootDir) != "" {
		args = append(args, "--root", rootDir)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = cleanEnvForChild()
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动新窗口进程失败: %v", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func buildIframeURL(baseURL, route string, ctlPort int, ctlToken string) string {
	target := strings.TrimRight(baseURL, "/")
	if route != "" {
		target += route
	} else {
		target += "/"
	}
	sep := "?"
	if strings.Contains(target, "?") {
		sep = "&"
	}
	if ctlPort > 0 && ctlToken != "" {
		return fmt.Sprintf("%s%svtlshell=1&vtlport=%d&vtltoken=%s", target, sep, ctlPort, url.QueryEscape(ctlToken))
	}
	return target + sep + "vtlshell=1"
}
