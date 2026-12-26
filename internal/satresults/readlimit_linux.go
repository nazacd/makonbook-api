package satresults

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"
)

// limitSelf lets this process take memory more bytes than it has now, and
// cpu of processor time; the kernel sees to both. It is also the first to go
// when its container runs out of memory, not the bot that started it.
func limitSelf(memory uint64, cpu time.Duration) error {
	statm, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return err
	}
	f := bytes.Fields(statm) // the sixth: data and stack, in pages
	if len(f) < 6 {
		return fmt.Errorf("/proc/self/statm: %q", statm)
	}
	pages, err := strconv.ParseUint(string(f[5]), 10, 64)
	if err != nil {
		return err
	}
	most := pages*uint64(os.Getpagesize()) + memory //nolint:gosec // a page's size is positive
	if err := syscall.Setrlimit(syscall.RLIMIT_DATA, &syscall.Rlimit{Cur: most, Max: most}); err != nil {
		return err
	}
	secs := uint64(cpu / time.Second) //nolint:gosec // a constant
	if err := syscall.Setrlimit(syscall.RLIMIT_CPU, &syscall.Rlimit{Cur: secs, Max: secs}); err != nil {
		return err
	}
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0) // a help, not a must
	return nil
}
