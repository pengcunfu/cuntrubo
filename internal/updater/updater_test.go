package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.0", 0},
		{"v0.1.0", "0.1.0", 0},
		{"0.1.1", "0.1.0", 1},
		{"0.1.0", "0.1.1", -1},
		{"0.2.0", "0.10.0", -1},
		{"1.0.0", "0.99.99", 1},
		{"0.1.0-beta.1", "0.1.0", -1},
		{"0.1.0", "0.1.0-beta.1", 1},
		{"0.1.0-beta.2", "0.1.0-beta.1", 1},
		{"0.1.0-beta.10", "0.1.0-beta.2", 1},
		{"0.1.0-alpha", "0.1.0-beta", -1},
	}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestParseManifest(t *testing.T) {
	sum := strings.Repeat("a", 64)
	good := `{"version":"v0.2.0","url":"https://example.com/cuntrubo.exe","sha256":"` + sum + `","assets":{"cli-linux-amd64":{"url":"https://example.com/cli","sha256":"` + sum + `"}}}`
	m, err := ParseManifest([]byte(good))
	if err != nil {
		t.Fatalf("ParseManifest good: %v", err)
	}
	if m.Version != "0.2.0" {
		t.Errorf("version = %q, want 0.2.0", m.Version)
	}
	if _, err := ParseManifest([]byte(string([]byte{0xEF,0xBB,0xBF}) + good)); err != nil {
		t.Errorf("BOM manifest should be accepted: %v", err)
	}

	bad := []string{
		``,
		`not json`,
		`{"version":"","url":"https://example.com/a","sha256":"` + sum + `"}`,
		`{"version":"abc","url":"https://example.com/a","sha256":"` + sum + `"}`,
		`{"version":"0.2.0","url":"ftp://example.com/a","sha256":"` + sum + `"}`,
		`{"version":"0.2.0","url":"https://example.com/a","sha256":"xyz"}`,
		`{"version":"0.2.0","url":"https://example.com/a"}`,
		`{"version":"0.2.0","url":"https://example.com/a","sha256":"` + sum + `","assets":{"cli-linux-amd64":{"url":"https://example.com/c"}}}`,
	}
	for _, s := range bad {
		if _, err := ParseManifest([]byte(s)); err == nil {
			t.Errorf("ParseManifest should reject: %s", s)
		}
	}
}

func TestCompare(t *testing.T) {
	sum := strings.Repeat("b", 64)
	m := Manifest{Version: "0.2.0", URL: "https://example.com/a.exe", SHA256: sum, Notes: "notes"}
	if info := Compare("0.1.0", m); !info.HasUpdate || info.LatestVersion != "0.2.0" || info.URL != m.URL || info.SHA256 != sum {
		t.Errorf("unexpected update info: %+v", info)
	}
	if info := Compare("0.2.0", m); info.HasUpdate {
		t.Errorf("same version should not report update: %+v", info)
	}
	if info := Compare("0.3.0", m); info.HasUpdate {
		t.Errorf("newer current should not report update: %+v", info)
	}
	if info := Compare("0.1.0", m); info.ReleaseURL != "https://github.com/pengcunfu/cuntrubo/releases/tag/v0.2.0" {
		t.Errorf("release url = %q", info.ReleaseURL)
	}
}

func TestDownloadVerify(t *testing.T) {
	payload := []byte("fake-binary-content-1234567890")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	sum := sha256.Sum256(payload)
	good := hex.EncodeToString(sum[:])

	dir := t.TempDir()
	var lastDone, lastTotal int64
	path, err := Download(context.Background(), srv.URL+"/cuntrubo.exe", good, dir, "cuntrubo.exe", func(done, total int64) {
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if lastDone != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Errorf("progress = %d/%d, want %d/%d", lastDone, lastTotal, len(payload), len(payload))
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(payload) {
		t.Errorf("downloaded content mismatch: %v", err)
	}

	// SHA256 不匹配应报错且不留下目标文件。
	badSum := strings.Repeat("0", 64)
	if _, err := Download(context.Background(), srv.URL+"/cuntrubo.exe", badSum, dir, "bad.exe", nil); err == nil || !strings.Contains(err.Error(), "SHA256") {
		t.Errorf("expected SHA256 error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad.exe")); err == nil {
		t.Errorf("bad.exe should not exist after checksum failure")
	}

	// 缺校验值应拒绝下载。
	if _, err := Download(context.Background(), srv.URL+"/cuntrubo.exe", "", dir, "x.exe", nil); err == nil {
		t.Errorf("expected error for missing sha256")
	}
}

func TestFetchManifestFromEnv(t *testing.T) {
	sum := strings.Repeat("c", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/404" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"version":"9.9.9","url":"https://example.com/a.exe","sha256":"` + sum + `"}`))
	}))
	defer srv.Close()

	t.Setenv(ManifestEnv, srv.URL+"/latest.json")
	info, err := Check("0.1.0")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "9.9.9" {
		t.Errorf("unexpected info: %+v", info)
	}

	t.Setenv(ManifestEnv, srv.URL+"/404")
	if _, err := Check("0.1.0"); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Errorf("expected HTTP 404 error, got %v", err)
	}

	t.Setenv(ManifestEnv, "http://127.0.0.1:1/unreachable")
	if _, err := Check("0.1.0"); err == nil || !strings.Contains(err.Error(), "无法获取更新清单") {
		t.Errorf("expected unreachable error, got %v", err)
	}
}

func TestAssetForCLI(t *testing.T) {
	sum := strings.Repeat("d", 64)
	m := Manifest{Version: "0.2.0", Assets: map[string]Asset{
		AssetCLIWindowsX64: {URL: "https://example.com/w.exe", SHA256: sum},
		AssetCLILinuxAmd64: {URL: "https://example.com/l", SHA256: sum},
		AssetCLILinuxArm64: {URL: "https://example.com/a", SHA256: sum},
	}}
	a, err := AssetForCLI(m)
	if err != nil {
		t.Fatalf("AssetForCLI: %v", err)
	}
	if a.URL == "" || a.SHA256 != sum {
		t.Errorf("unexpected asset: %+v", a)
	}
	if _, err := AssetForCLI(Manifest{Version: "0.2.0"}); err == nil {
		t.Errorf("expected error when asset missing")
	}
}
