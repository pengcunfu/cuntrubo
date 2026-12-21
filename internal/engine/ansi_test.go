package engine

import "testing"

func TestStripANSI(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"plain log", "plain log"},
		{"\x1b[36mINFO\x1b[0m[0384] outbound connection", "INFO[0384] outbound connection"},
		{"\x1b[1;32mOK\x1b[0m", "OK"},
		{"\x1b]0;title\x07body", "body"},
		{"a\x1b[Kb", "ab"},
	}
	for _, c := range cases {
		if got := stripANSI(c.in); got != c.want {
			t.Errorf("stripANSI(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
