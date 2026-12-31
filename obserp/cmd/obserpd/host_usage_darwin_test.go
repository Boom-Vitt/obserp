//go:build darwin && !ios && !mobileembed && cgo

package main

import (
	"testing"
	"time"
)

func TestHostUsageMac(t *testing.T) {
	hostUsage()
	time.Sleep(1100 * time.Millisecond)
	got := hostUsage()
	t.Logf("host percentages %v", got)
	for _, metric := range []string{"cpu", "ram"} {
		if _, ok := got[metric]; !ok {
			t.Errorf("missing %s", metric)
		}
	}
	for k, n := range got {
		if n < 0 || n > 100 {
			t.Errorf("%s out of range", k)
		}
	}
}
