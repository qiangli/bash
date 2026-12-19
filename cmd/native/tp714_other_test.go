//go:build unix && !linux

package native_test

import "testing"

// The blocked-read fault-signal fixture is Linux-specific.
func checkTP714(t *testing.T, path string) {}
