//go:build race

package satresults

// raceRoom: the race detector keeps several bytes for each of the program's,
// and they count towards the reader's memory; reading is slower by as much.
const raceRoom = 8
