//go:build race

package transport

// raceEnabled lets timing gates skip under the race detector, which slows
// large transfers past the production recovery deadlines.
const raceEnabled = true
