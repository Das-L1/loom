package trigger

import (
	"testing"
	"time"

	"github.com/Das-L1/loom/internal/registry"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestNextFireInterval(t *testing.T) {
	now := at("2026-08-14T12:00:00Z")

	got, err := NextFire("interval", 300, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if want := now.Add(5 * time.Minute); !got.Equal(want) {
		t.Fatalf("next fire %s, want %s", got, want)
	}
}

func TestNextFireRejectsAnImpossibleInterval(t *testing.T) {
	if _, err := NextFire("interval", 0, "", time.Now()); err == nil {
		t.Fatal("a zero interval was accepted, which would busy-loop the daemon")
	}
}

// The daily case is the one worth testing carefully: it is the only schedule
// whose next fire is not simply "a while from now", and waiting a day to find
// out it was wrong is not an option.
func TestNextFireDaily(t *testing.T) {
	cases := []struct {
		now, at, want string
	}{
		// Later today.
		{"2026-08-14T08:00:00Z", "09:00", "2026-08-14T09:00:00Z"},
		// Already past, so tomorrow.
		{"2026-08-14T10:00:00Z", "09:00", "2026-08-15T09:00:00Z"},
		// Exactly now counts as past, otherwise it would fire in a tight loop
		// for the whole of that second.
		{"2026-08-14T09:00:00Z", "09:00", "2026-08-15T09:00:00Z"},
		// Across a month boundary.
		{"2026-08-31T23:00:00Z", "07:30", "2026-09-01T07:30:00Z"},
		// Midnight.
		{"2026-08-14T23:59:00Z", "00:00", "2026-08-15T00:00:00Z"},
	}
	for _, c := range cases {
		got, err := NextFire("daily", 0, c.at, at(c.now))
		if err != nil {
			t.Fatalf("now %s at %s: %v", c.now, c.at, err)
		}
		if want := at(c.want); !got.Equal(want) {
			t.Errorf("now %s at %s: next fire %s, want %s", c.now, c.at, got, want)
		}
	}
}

func TestNextFireRejectsBadTimes(t *testing.T) {
	for _, bad := range []string{"", "9", "25:00", "12:61", "noon", "12:xx"} {
		if _, err := NextFire("daily", 0, bad, time.Now()); err == nil {
			t.Errorf("time %q was accepted", bad)
		}
	}
}

// Every trigger must be recognised as one, or the daemon will not bind it and
// the editor will not offer it as a starting point.
func TestTriggersAreRecognisedAsTriggers(t *testing.T) {
	for _, typ := range []string{
		"trigger.schedule", "trigger.mqtt", "trigger.webhook", "trigger.file",
	} {
		def, ok := registry.Get(typ)
		if !ok {
			t.Fatalf("%s is not registered", typ)
		}
		if !def.IsTrigger() {
			t.Errorf("%s is not classified as a trigger", typ)
		}
		if len(def.Outputs) == 0 {
			t.Errorf("%s has no outputs", typ)
		}
	}
}
