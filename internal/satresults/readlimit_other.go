//go:build !linux

package satresults

import "time"

// limitSelf: only Linux, where the servers run, limits the memory; elsewhere
// (a developer's machine) the reader is only stopped on time.
func limitSelf(uint64, time.Duration) error { return nil }
