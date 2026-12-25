package parents

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

var start = time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)

// guess tries wrong codes as fast as it is let, from as many networks as it
// has and with a new phone each time, and says how many it had in a time.
func guess(g *guard, networks int, during time.Duration) (n int) {
	for at := start; at.Before(start.Add(during)); at = at.Add(time.Minute) {
		for i := range networks {
			for {
				if t, _ := g.begin(fmt.Sprint("net", i), fmt.Sprint("phone", n), at); t == nil {
					break
				}
				n++
			}
		}
	}
	return n
}

// What spec 12.2 says guessing costs: these are the numbers its times come from.
func TestGuessing(t *testing.T) {
	day := 24 * time.Hour
	for _, c := range []struct {
		networks int
		during   time.Duration
		want     int
	}{
		{1, 10 * time.Minute, 10}, {1, time.Hour, 20}, {1, day, 40}, {1, 10 * day, 400},
		{50, 15 * time.Minute, 30}, {50, time.Hour, 60}, {50, day, 24 * 60},
	} {
		if got := guess(newGuard(), c.networks, c.during); got != c.want {
			t.Errorf("%d networks in %v: %d wrong codes, want %d", c.networks, c.during, got, c.want)
		}
	}
}

// A parent who mistypes waits for minutes, and then gets in.
func TestMistyping(t *testing.T) {
	g := newGuard()
	for i := range 5 {
		if try, wait := g.begin("home", "phone", start.Add(time.Duration(i)*10*time.Second)); try == nil {
			t.Fatalf("mistyped %d times: wait %v", i, wait)
		}
	}
	try, wait := g.begin("home", "phone", start.Add(time.Minute))
	if try != nil || wait != 4*time.Minute {
		t.Fatalf("after five: wait %v", wait)
	}
	// Asking again meanwhile makes it no longer; another phone at home isn't stopped.
	if _, wait = g.begin("home", "phone", start.Add(2*time.Minute)); wait != 3*time.Minute {
		t.Errorf("asking again: wait %v", wait)
	}
	if try, _ = g.begin("home", "another", start.Add(2*time.Minute)); try == nil {
		t.Error("another phone at home waits too")
	}
	if try, _ = g.begin("home", "phone", start.Add(5*time.Minute)); try == nil {
		t.Error("five minutes later")
	}
}

// Sixty parents in a class on one Wi-Fi: right codes cost nothing, and one in
// three mistypes once. Everybody is in at the first right code.
func TestClassOnOneWiFi(t *testing.T) {
	g := newGuard()
	for i := range 60 {
		at, phone := start.Add(time.Duration(i)*10*time.Second), fmt.Sprint("phone", i)
		if i%3 == 0 {
			if try, wait := g.begin("school", phone, at); try == nil {
				t.Fatalf("parent %d mistypes: wait %v", i, wait)
			}
		}
		try, wait := g.begin("school", phone, at)
		if try == nil {
			t.Fatalf("parent %d: wait %v", i, wait)
		}
		try.right(int32(i))
	}
	// One child again and again gives nothing more.
	g = newGuard()
	for range 100 {
		try, _ := g.begin("net", "phone", start)
		try.right(1)
	}
	n := 0
	for try, _ := g.begin("net", "0", start); try != nil; try, _ = g.begin("net", fmt.Sprint(n), start) {
		n++
	}
	if n != 10+networkMore {
		t.Errorf("%d wrong codes after one child's 100 times", n)
	}
}

// Many at once have no more tries than one after another, and what is
// neither right nor wrong isn't counted.
func TestGuardAtOnce(t *testing.T) {
	g := newGuard()
	var wg sync.WaitGroup
	var mu sync.Mutex
	taken := 0
	for i := range 40 {
		wg.Go(func() {
			if try, _ := g.begin("net", fmt.Sprint(i), start); try != nil {
				mu.Lock()
				taken++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if taken != 10 {
		t.Errorf("%d at once", taken)
	}
	try, _ := g.begin("other", "p", start)
	try.undo()
	if n := len(g.networks["other"].wrong) + len(g.phones["p"].wrong); n != 0 {
		t.Errorf("undone, and still counted: %d", n)
	}
	// Nothing is kept for ever.
	g.begin("later", "q", start.Add(25*time.Hour))
	if len(g.networks) != 1 || len(g.phones) != 1 || len(g.school.wrong) != 1 {
		t.Errorf("kept: %d networks, %d phones, %d of the school's", len(g.networks), len(g.phones), len(g.school.wrong))
	}
}

func TestNetwork(t *testing.T) {
	for ip, want := range map[string]string{"203.0.113.7": "203.0.113.7", "2001:db8:1:2:aaaa::1": "2001:db8:1:2::/64",
		"2001:db8:1:2:bbbb::9": "2001:db8:1:2::/64", "fe80::1%eth0": "fe80::/64", "?": "?"} {
		if got := network(ip); got != want {
			t.Errorf("network(%q) = %q, want %q", ip, got, want)
		}
	}
}
