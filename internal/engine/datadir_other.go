//go:build !windows && !linux

package engine

import (
	"os"
	"path/filepath"
)

// documentsDir 返回当前用户的「文档」目录。
func documentsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Documents"), nil
}
