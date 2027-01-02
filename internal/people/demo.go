package people

// IsDemo says whether an id is one of the stores' reviewers' made-up people
// (internal/demo: -1 … -999999). Further down are the accounts made in the
// app and the support teachers the office made, who are real.
func IsDemo[T ~int32 | ~int64](id T) bool { return id < 0 && id > -1_000_000 }
