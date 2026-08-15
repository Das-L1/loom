package proxmox

import "testing"

func TestHumanDuration(t *testing.T) {
	cases := []struct {
		secs int64
		want string
	}{
		{0, "0m"},
		{45, "0m"},
		{60, "1m"},
		{3700, "1h 1m"},
		{86400, "1d 0h"},
		{12*86400 + 4*3600 + 5*60, "12d 4h"},
	}
	for _, c := range cases {
		if got := humanDuration(c.secs); got != c.want {
			t.Errorf("humanDuration(%d) = %q, want %q", c.secs, got, c.want)
		}
	}
}

func TestPercentOf(t *testing.T) {
	if got := percentOf(25, 100); got != 25 {
		t.Errorf("percentOf(25,100) = %v, want 25", got)
	}
	if got := percentOf(1, 3); got != 33.3 {
		t.Errorf("percentOf(1,3) = %v, want 33.3", got)
	}
	if got := percentOf(10, 0); got != 0 {
		t.Errorf("percentOf(10,0) = %v, want 0 (no divide by zero)", got)
	}
}

func TestGib(t *testing.T) {
	if got := gib(1 << 30); got != 1 {
		t.Errorf("gib(1GiB) = %v, want 1", got)
	}
	if got := gib(75 << 30); got != 75 {
		t.Errorf("gib(75GiB) = %v, want 75", got)
	}
}
