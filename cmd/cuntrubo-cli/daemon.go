package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cuntrubo/internal/engine"
)

// 控制端口：随机生成、保存在数据目录 control.token，仅本机可访问。
func controlPath(store *engine.Store) string { return filepath.Join(store.Dir(), "control.addr") }
func pidPath(store *engine.Store) string     { return filepath.Join(store.Dir(), "cuntrubo.pid") }
func lockPath(store *engine.Store) string    { return filepath.Join(store.Dir(), "cuntrubo.lock") }

// controlServer 在守护进程内启动控制 HTTP 服务。
func controlServer(eng *engine.Engine, store *engine.Store, stopFunc func()) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return
	}
	addr := ln.Addr().String()
	_ = writeFileAtomicSimple(controlPath(store), []byte(addr))

	mux := http.NewServeMux()
	var mu sync.Mutex
	delays := map[string]uint16{}

	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		dl := make(map[string]uint16, len(delays))
		for k, v := range delays {
			dl[k] = v
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"status": eng.Status(),
			"delays": dl,
			"count":  len(store.Profiles()),
		})
	})

	mux.HandleFunc("/select", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		if err := eng.SelectNode(id); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/mode", func(w http.ResponseWriter, r *http.Request) {
		v := r.URL.Query().Get("value")
		if err := eng.SetMode(v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/reload", func(w http.ResponseWriter, r *http.Request) {
		if err := eng.Reload(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/delay", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		var list []engine.Profile
		if id != "" {
			p, ok := store.GetProfile(id)
			if !ok {
				http.Error(w, "节点不存在", http.StatusNotFound)
				return
			}
			list = []engine.Profile{p}
		} else {
			list = store.Sorted()
		}
		// 批量延迟测试：走引擎的高并发延迟测试（与桌面端「全部测速」同一条路径）
		settings := store.Settings()
		results := make([]engine.TestResult, len(list))
		conc := engine.TestConcurrencyForDelay(settings)
		engine.RunPool(context.Background(), len(list), conc, func(i int) {
			results[i] = eng.DelayTestResult(list[i].ID, true)
		})
		_ = eng.Results.Save()
		outDelays := map[string]uint16{}
		outErrs := map[string]string{}
		for _, res := range results {
			if res.OK {
				outDelays[res.ID] = uint16(res.DelayMs)
				mu.Lock()
				delays[res.ID] = uint16(res.DelayMs)
				mu.Unlock()
			} else if res.Err != "" {
				outErrs[res.ID] = res.Err
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"delays": outDelays, "errors": outErrs})
	})

	mux.HandleFunc("/speedtest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		id := r.URL.Query().Get("id")
		var ids []string
		if id != "" {
			if _, ok := store.GetProfile(id); !ok {
				http.Error(w, "节点不存在", http.StatusNotFound)
				return
			}
			ids = []string{id}
		}
		// 同步等待（客户端最多等 3~5 分钟）
		results, err := eng.TestAll(ids)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"results": results})
	})

	mux.HandleFunc("/stop", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		go stopFunc()
	})

	srv := &http.Server{Handler: mux}
	_ = srv.Serve(ln)
}

func writeFileAtomicSimple(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// controlRequest 向守护进程控制端口发送请求。
func controlRequest(store *engine.Store, method, path string) ([]byte, bool) {
	return controlRequestTimeout(store, method, path, 60*time.Second)
}

// controlRequestTimeout 同 controlRequest，可指定超时（批量测速需要较长超时）。
func controlRequestTimeout(store *engine.Store, method, path string, timeout time.Duration) ([]byte, bool) {
	b, err := os.ReadFile(controlPath(store))
	if err != nil {
		return nil, false
	}
	addr := strings.TrimSpace(string(b))
	if addr == "" {
		return nil, false
	}
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequest(method, "http://"+addr+path, nil)
	if err != nil {
		return nil, false
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return body, false
	}
	return body, true
}

func sendControl(store *engine.Store, path string) bool {
	_, ok := controlRequest(store, "POST", "/"+path)
	return ok
}

// ---------- 进程管理（跨平台） ----------

func spawnDaemon(exe string, args []string, store *engine.Store) error {
	// 去掉可能存在的 -d/--daemon，通常由调用方保证
	clean := []string{}
	child := false
	for _, a := range args {
		if a == "-d" || a == "--daemon" {
			continue
		}
		if a == "--child" {
			child = true
			continue
		}
		clean = append(clean, a)
	}
	if len(clean) == 0 {
		clean = []string{"run"}
	}
	clean = append(clean, "--data-dir", store.Dir())
	if !child {
		clean = append(clean, "--child")
	}

	cmd := exec.Command(exe, clean...)
	cmd.Stdin = nil
	devNull, _ := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	logFile, lerr := os.OpenFile(daemonLogPath(store), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if lerr == nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	} else if devNull != nil {
		cmd.Stdout = devNull
		cmd.Stderr = devNull
	}
	setDetach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("后台启动失败: %w", err)
	}
	_ = cmd.Process.Release()

	// 等待控制端口就绪
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if isRunning(store) {
			fmt.Printf("已在后台启动（PID %d），日志: %s\n", readPID(store), daemonLogPath(store))
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("后台进程未能在 10 秒内就绪，请查看日志: %s", daemonLogPath(store))
}

func daemonLogPath(store *engine.Store) string {
	return filepath.Join(store.Dir(), "daemon.log")
}

func readPID(store *engine.Store) int {
	b, err := os.ReadFile(pidPath(store))
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return pidAlive(p)
}

func isRunning(store *engine.Store) bool {
	pid := readPID(store)
	if pid <= 0 {
		return false
	}
	if !processAlive(pid) {
		_ = os.Remove(pidPath(store))
		return false
	}
	return true
}

func acquireLock(store *engine.Store) bool {
	if isRunning(store) {
		return false
	}
	_ = os.WriteFile(lockPath(store), []byte(hex.EncodeToString(randBytes(8))), 0o600)
	_ = os.WriteFile(pidPath(store), []byte(strconv.Itoa(os.Getpid())), 0o600)
	return true
}

func releaseLock(store *engine.Store) {
	if readPID(store) == os.Getpid() {
		_ = os.Remove(pidPath(store))
		_ = os.Remove(lockPath(store))
		_ = os.Remove(controlPath(store))
	}
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// cmdFixKey 用于修复旧版本生成的监听配置（占位命令，保留扩展）。
func cmdFixKey(store *engine.Store) {
	_ = store
	fmt.Println("无需修复")
}
