// Package clock is an injectable source of the current time.
package clock

import "time"

// Func returns the current time. A type that needs a clock tests can fake
// has a Func field: nil (the zero value) means time.Now, so callers just
// call Now on it.
type Func func() time.Time

// Now returns f(), or time.Now() when f is nil.
func (f Func) Now() time.Time {
	if f == nil {
		return time.Now()
	}
	return f()
}
