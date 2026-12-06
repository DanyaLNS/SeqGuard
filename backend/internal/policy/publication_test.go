package policy

import (
	"testing"
	"time"
)

func TestAllowPublication(t *testing.T) {
	for _, test := range []struct {
		age           time.Duration
		hasRead, want bool
	}{
		{ReviewDelay, false, false},
		{-time.Second, true, false},
		{ReviewDelay - time.Nanosecond, true, false},
		{ReviewDelay, true, true},
	} {
		if got := AllowPublication(test.age, test.hasRead); got != test.want {
			t.Errorf("AllowPublication(%s, %t) = %t, want %t", test.age, test.hasRead, got, test.want)
		}
	}
}
