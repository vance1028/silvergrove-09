package domain

import "time"

// Clock abstracts time so business deadlines can be tested deterministically.
type Clock interface {
	Now() time.Time
}

// RealClock returns wall-clock time.
type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }
