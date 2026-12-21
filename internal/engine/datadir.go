package engine

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// DefaultDataDir 返回默认数据目录：<文档目录>/FNSoftware/CunTrubo。
// 环境变量 CUNTRUBO_HOME 优先。
func DefaultDataDir() (string, error) {
	if v := os.Getenv("CUNTRUBO_HOME"); v != "" {
		return v, nil
	}
	docs, err := documentsDir()
	if err != nil || docs == "" {
		// 文档目录不可用时退回用户配置目录
		base, err2 := os.UserConfigDir()
		if err2 != nil {
			return "", err2
		}
		return filepath.Join(base, "cuntrubo"), nil
	}
	return filepath.Join(docs, "FNSoftware", "CunTrubo"), nil
}

// legacyDataDir 返回旧版本的默认数据目录（用户配置目录下的 cuntrubo）。
func legacyDataDir() string {
	if base, err := os.UserConfigDir(); err == nil && base != "" {
		return filepath.Join(base, "cuntrubo")
	}
	return ""
}

// MigrateLegacyDataDir 把旧版本默认数据目录的内容迁移到新目录。
// 仅当新目录尚不存在且旧目录存在时执行；同盘直接重命名，跨盘复制后删除旧目录。
func MigrateLegacyDataDir(newDir string) error {
	old := legacyDataDir()
	if old == "" || newDir == "" || samePath(old, newDir) {
		return nil
	}
	if _, err := os.Stat(newDir); err == nil {
		return nil // 新目录已存在，不覆盖
	}
	info, err := os.Stat(old)
	if err != nil || !info.IsDir() {
		return nil // 没有旧数据
	}
	if err := os.MkdirAll(filepath.Dir(newDir), 0o755); err != nil {
		return err
	}
	if err := os.Rename(old, newDir); err == nil {
		return nil
	}
	if err := copyDir(old, newDir); err != nil {
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}

func samePath(a, b string) bool {
	ca, errA := filepath.Abs(a)
	cb, errB := filepath.Abs(b)
	if errA != nil {
		ca = filepath.Clean(a)
	}
	if errB != nil {
		cb = filepath.Clean(b)
	}
	return strings.EqualFold(ca, cb)
}

func copyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, ent := range entries {
		sp := filepath.Join(src, ent.Name())
		dp := filepath.Join(dst, ent.Name())
		if ent.IsDir() {
			if err := copyDir(sp, dp); err != nil {
				return err
			}
			continue
		}
		if err := copyFile(sp, dp); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
