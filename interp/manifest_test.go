package interp

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiangli/bash/polyglot"
	"github.com/qiangli/bash/syntax"
)

func manifestScript(t *testing.T, stub, script string) string {
	t.Helper()
	dir := t.TempDir()
	polyglot.RegisterLanguage(polyglot.TextRow("pyproject", nil, polyglot.Text{
		Type: "pyproject", FileName: "pyproject.toml", Tool: "uv",
		Verbs: []polyglot.Verb{{Name: "run", Args: []string{"run", "--project", "{dir}"}}},
	}))
	const prefix = `#!/bin/sh
[ "$1" = run ] && [ "$2" = --project ] && [ -f "$3/pyproject.toml" ] || exit 90
shift 3
`
	if err := os.WriteFile(filepath.Join(dir, "uv"), []byte(prefix+stub+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return "~~~pyproject as py\n[project]\n~~~\nset -uo pipefail\n" + script
}

func manifestRun(t *testing.T, stub, script string) (string, string, error) {
	t.Helper()
	src := manifestScript(t, stub, script)
	var out, diag bytes.Buffer
	r, err := New(StdIO(nil, &out, &diag), Dir(t.TempDir()), Lang(syntax.LangBashPP))
	if err != nil {
		t.Fatal(err)
	}
	parser := syntax.NewParser(syntax.Variant(syntax.LangBashPP))
	file, parseErr := parser.Parse(strings.NewReader(src), "manifest.bsh")
	if parseErr == nil {
		err = r.Run(context.Background(), file)
	} else {
		// Bashy's script reader executes the parsed prefix when a later statement fails to parse.
		for _, stmt := range file.Stmts {
			err = r.Run(context.Background(), stmt)
			if r.Exited() || (err != nil && !errors.As(err, new(ExitStatus))) {
				break
			}
		}
		if err == nil {
			err = parseErr
		}
	}
	return out.String(), diag.String(), err
}

func TestManifestStatement(t *testing.T) {
	out, diag, err := manifestRun(t, "echo 'stmt ok'", `py.run("python", "-c", "print('stmt ok')"); echo "status=$?"
py.run("python") || echo failed`)
	if out != "stmt ok\nstatus=0\nstmt ok\n" || diag != "" || err != nil {
		t.Fatalf("stdout=%q stderr=%q err=%v", out, diag, err)
	}
}

func TestManifestArrayArguments(t *testing.T) {
	out, diag, err := manifestRun(t, `printf '<%s>' "$@"`, `args=("-c" "two words" "" last)
out := py.run("python", "${args[@]}")
echo "$out"`)
	if err != nil || diag != "" || out != "<python><-c><two words><><last>\n" {
		t.Fatalf("stdout=%q stderr=%q err=%v", out, diag, err)
	}
}

func TestManifestStream(t *testing.T) {
	dir := t.TempDir()
	diag, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer diag.Close()
	t.Setenv("PROBE_DIR", dir)
	src := manifestScript(t, `echo first
echo diagnostic >&2
i=0
while [ ! -f "$PROBE_DIR/read" ] || [ ! -s "$PROBE_DIR/stderr" ]; do
  i=$((i+1)); [ "$i" -lt 100 ] || exit 19
  sleep .02
done
echo second`, `py.run("python") | while read -r line; do echo "$line"; : > "$PROBE_DIR/read"; done`)
	var out bytes.Buffer
	r, err := New(StdIO(nil, &out, diag), Lang(syntax.LangBashPP))
	if err != nil {
		t.Fatal(err)
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP)).Parse(strings.NewReader(src), "stream.bsh")
	if err != nil {
		t.Fatal(err)
	}
	err = r.Run(context.Background(), f)
	stderr, readErr := os.ReadFile(diag.Name())
	if readErr != nil {
		t.Fatal(readErr)
	}
	if err != nil || out.String() != "first\nsecond\n" || string(stderr) != "diagnostic\n" {
		t.Fatalf("stdout=%q stderr=%q err=%v", out.String(), stderr, err)
	}
}

func TestManifestStatus(t *testing.T) {
	out, diag, err := manifestRun(t, `exit "$1"`, `py.run("3"); echo "status=$?"
set -e
py.run("4") || echo "or=$?"
py.run("5") && echo unexpected
if py.run("0"); then echo ok; fi
if py.run("6"); then echo unexpected; fi
out, problem := py.run("7")
echo "$out|$problem"
py.run("8")
echo unreachable`)
	if !errors.Is(err, ExitStatus(8)) || diag != "" || out != "status=3\nor=4\nok\n|text fence pyproject.run: uv exited 7\n" {
		t.Fatalf("stdout=%q stderr=%q err=%v", out, diag, err)
	}
}
