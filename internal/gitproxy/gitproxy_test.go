package gitproxy

import (
	"os/exec"
	"strings"
	"testing"
)

func TestURLFromListen(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"127.0.0.1:7890", "http://127.0.0.1:7890"},
		{"0.0.0.0:7890", "http://127.0.0.1:7890"},
		{":7890", "http://127.0.0.1:7890"},
		{"[::]:7890", "http://127.0.0.1:7890"},
		{"[::1]:7890", "http://[::1]:7890"},
		{"192.168.1.5:1080", "http://192.168.1.5:1080"},
	}
	for _, c := range cases {
		got, err := URLFromListen(c.in)
		if err != nil {
			t.Fatalf("URLFromListen(%q) error: %v", c.in, err)
		}
		if got != c.want {
			t.Errorf("URLFromListen(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	for _, bad := range []string{"", "7890", "127.0.0.1"} {
		if _, err := URLFromListen(bad); err == nil {
			t.Errorf("URLFromListen(%q) expected error", bad)
		}
	}
}

func TestSetGetClear(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	orig, _ := Get()
	t.Cleanup(func() {
		if orig != "" {
			_ = Set(orig)
		} else {
			_ = Clear()
		}
	})

	if err := Set("http://127.0.0.1:7890"); err != nil {
		t.Fatal(err)
	}
	got, err := Get()
	if err != nil {
		t.Fatal(err)
	}
	if got != "http://127.0.0.1:7890" {
		t.Fatalf("Get() = %q", got)
	}
	on, err := Enabled()
	if err != nil || !on {
		t.Fatalf("Enabled() = %v, %v", on, err)
	}

	// 重复设置应覆盖而非追加
	if err := Set("http://127.0.0.1:7891"); err != nil {
		t.Fatal(err)
	}
	raw, _ := output("config", "--global", "--get-all", "http.proxy")
	if strings.Count(strings.TrimSpace(raw), "\n") != 0 {
		t.Fatalf("http.proxy has multiple entries: %q", raw)
	}
	if got, _ := Get(); got != "http://127.0.0.1:7891" {
		t.Fatalf("Get() after overwrite = %q", got)
	}

	if err := Clear(); err != nil {
		t.Fatal(err)
	}
	if on, _ := Enabled(); on {
		t.Fatal("Enabled() still true after Clear")
	}
	// 再次 Clear 应幂等
	if err := Clear(); err != nil {
		t.Fatalf("second Clear: %v", err)
	}
}
