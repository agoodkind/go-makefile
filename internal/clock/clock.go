// Package clock supplies the current time for command operations.
package clock

import "time"

// Now returns the current local time.
//
// Convert the result to UTC for a release timestamp.
//
//	now := Now().UTC()
func Now() time.Time {
	return time.Now()
}
