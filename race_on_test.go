//go:build race

package fastcopier

// raceEnabled skips allocation tests: under -race sync.Pool drops items at random.
const raceEnabled = true
