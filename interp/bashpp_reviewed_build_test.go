package interp

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiangli/bash/expand"
)

func TestBashPPReviewedBuildEnvironment(t *testing.T) {
	wrongRoot := filepath.Join(t.TempDir(), "wrong-sdk")
	env := setEnvString(os.Environ(), "GOROOT", wrongRoot)
	env = setEnvString(env, "GOTOOLCHAIN", "go1.27.0")
	r, err := New(Env(expand.ListEnviron(env...)))
	if err != nil {
		t.Fatal(err)
	}
	r.Reset()
	req, err := r.bashPPEvalRequest()
	if err != nil {
		t.Fatal(err)
	}
	// The verified identity must also win at the child boundary when a
	// request carries an inherited SDK environment.
	req.Env = env
	req.BuildEnv = env
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(source, []byte("package main\nimport \"fmt\"\nfunc main() { fmt.Println(42) }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(req.internalBuildGo(), "build", "-o", filepath.Join(dir, "helper"), source)
	cmd.Env = setEnvString(req.internalBuildEnv(), "GOWORK", "off")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build with inherited wrong SDK: %v\n%s", err, out)
	}
	for _, entry := range req.BuildEnv {
		if entry == "GOROOT="+req.BuildRoot {
			t.Fatal("build mutated request environment")
		}
	}
}

func TestBashPPReviewedGoIdentityEnvironment(t *testing.T) {
	t.Setenv("GOROOT", filepath.Join(t.TempDir(), "wrong-sdk"))
	t.Setenv("GOTOOLCHAIN", "go1.27.0")
	identity, err := bashPPReviewedGoIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if identity.Version != bashPPReviewedGoVersion {
		t.Fatalf("version = %s", identity.Version)
	}
	for _, test := range []struct {
		name   string
		mutate func(*bashPPGoIdentityInfo)
		want   string
	}{
		{"version", func(v *bashPPGoIdentityInfo) { v.Version = "go1.27.0" }, "not reviewed"},
		{"digest", func(v *bashPPGoIdentityInfo) { v.SHA256 = strings.Repeat("0", 64) }, "checksum"},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed := identity
			test.mutate(&changed)
			if err := validateBashPPGoIdentity(changed, bashPPGoReviews); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("validation = %v, want %s", err, test.want)
			}
		})
	}
}
