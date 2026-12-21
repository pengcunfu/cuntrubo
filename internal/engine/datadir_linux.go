//go:build linux

package engine

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// documentsDir 返回当前用户的「文档」目录，优先读取 XDG 用户目录配置。
func documentsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if f, err := os.Open(filepath.Join(home, ".config", "user-dirs.dirs")); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if !strings.HasPrefix(line, "XDG_DOCUMENTS_DIR=") {
				continue
			}
			v := strings.Trim(strings.TrimPrefix(line, "XDG_DOCUMENTS_DIR="), `"`)
			v = strings.ReplaceAll(v, "$HOME", home)
			if v != "" {
				return v, nil
			}
		}
	}
	return filepath.Join(home, "Documents"), nil
}
