// Copyright (c) 2026, the bash authors
// See LICENSE for licensing information

package interp_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gnuBash returns a real GNU bash to use as a test oracle, never a shim. On a
// host that runs agent sessions through bashy's agent-shell shims
// (`bashy install-agent` puts ~/.bashy/shims first on PATH), PATH's `bash` is
// bashy itself, so a test comparing the interpreter with "bash" compared bashy
// with bashy and failed (story e78196c5d939). The first `bash` on PATH whose
// --version starts with "GNU bash" wins; bashy prints "bashy, GNU Bash 5.3
// compatible ...". ok is false when the host has no GNU bash.
func gnuBash(t testing.TB) (path string, ok bool) {
	t.Helper()
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		cand := filepath.Join(dir, "bash")
		if fi, err := os.Stat(cand); err != nil || fi.IsDir() {
			continue
		}
		out, err := exec.Command(cand, "--version").Output()
		if err == nil && strings.HasPrefix(string(out), "GNU bash") {
			return cand, true
		}
	}
	return "", false
}

// requireGNUBash is gnuBash for tests that cannot run without the oracle.
func requireGNUBash(t testing.TB) string {
	t.Helper()
	path, ok := gnuBash(t)
	if !ok {
		t.Skip("no GNU bash on PATH to compare with (a bash shim that is not GNU bash is never used as the oracle)")
	}
	return path
}
