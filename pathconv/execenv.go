package pathconv

import "strings"

// ParseBashyEnv parses the shell's opt-in native path conversion list.
func ParseBashyEnv(spec string) map[string]byte {
	var m map[string]byte
	for entry := range strings.SplitSeq(spec, ":") {
		name, flags, ok := strings.Cut(entry, "/")
		if !ok || name == "" {
			continue
		}
		var flag byte
		switch {
		case strings.ContainsRune(flags, 'l'):
			flag = 'l'
		case strings.ContainsRune(flags, 'p'):
			flag = 'p'
		default:
			continue
		}
		if m == nil {
			m = make(map[string]byte)
		}
		m[strings.ToUpper(name)] = flag
	}
	return m
}

// NativeExecPathListMounts converts the shell's PATH spelling for a native child.
func NativeExecPathListMounts(m *Mounts, value string) string {
	if !strings.Contains(value, "/") {
		return value
	}
	return NativePathListMounts(m, value)
}

// NativeExecEnvMountsMode converts the path variables the shell hands native
// children, without changing the input. Non-Windows environments are unchanged.
func NativeExecEnvMountsMode(m *Mounts, env []string, windows bool) []string {
	return nativeChildEnv(m, env, windows, false)
}

func nativeChildEnv(m *Mounts, env []string, windows, goPaths bool) []string {
	if !windows {
		return env
	}
	var opted map[string]byte
	for _, kv := range env {
		if name, value, ok := strings.Cut(kv, "="); ok && strings.EqualFold(name, "BASHYENV") {
			opted = ParseBashyEnv(value)
			break
		}
	}
	var out []string
	for i, kv := range env {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || value == "" {
			continue
		}
		var converted string
		upper := strings.ToUpper(name)
		if goPaths && (upper == "PATH" || upper == "GOPATH") {
			converted = NativeExecPathListMounts(m, value)
		} else if goPaths && (upper == "HOME" || upper == "APPDATA" || upper == "LOCALAPPDATA" || upper == "USERPROFILE" || upper == "TEMP" || upper == "TMP" || upper == "GOENV" || upper == "GOCACHE" || upper == "GOMODCACHE" || upper == "GOROOT" || upper == "GOTMPDIR" || upper == "GOWORK" || upper == "BASHY_HOME" || upper == "XDG_CONFIG_HOME") {
			converted = NativePathMounts(m, value)
		} else if goPaths && (upper == "CC" || upper == "CXX" || upper == "AR") {
			converted = nativeLeadingPath(m, value)
		} else if goPaths && upper == "GOFLAGS" {
			converted = nativeGoFlags(m, value)
		} else if flag, listed := opted[upper]; listed {
			if flag == 'l' {
				converted = NativePathList(value)
			} else {
				converted = NativePath(value)
			}
		} else if strings.EqualFold(name, "PATH") {
			converted = NativeExecPathListMounts(m, value)
		} else if strings.EqualFold(name, "TMP") || strings.EqualFold(name, "TEMP") || strings.EqualFold(name, "USERPROFILE") {
			// TMP and TEMP are Windows' own variables, not shell text: every
			// native program reads them to find the temp directory, this
			// shell included (os.TempDir backs the /tmp mount). Handing a
			// child the shell's spelling makes ITS /tmp resolve to a
			// drive-relative \tmp that does not exist, which took 15
			// fixtures with it. The POSIX spelling belongs in TMPDIR, which
			// the shell owns and passes through untouched. USERPROFILE is
			// the same kind of variable: podman panicked on /c/Users/x.
			converted = NativePathMounts(m, value)
		} else {
			continue
		}
		if converted == value {
			continue
		}
		if out == nil {
			out = append([]string(nil), env...)
		}
		out[i] = name + "=" + converted
	}
	if out != nil {
		return out
	}
	return env
}

// NativeGoEnvMountsMode prepares the OS path values consumed by Go processes.
func NativeGoEnvMountsMode(m *Mounts, env []string, windows bool) []string {
	return nativeChildEnv(m, env, windows, true)
}

// nativeLeadingPath converts a CC/CXX/AR-style value: a bare compiler path,
// or a compiler path followed by arguments ("ccache gcc"), of which only the
// leading word is a path. NativePathMounts already no-ops a value that does
// not start with "/", so a bare flag like "-m32" (no path at all) is left as
// it is too.
func nativeLeadingPath(m *Mounts, value string) string {
	word, rest, hasRest := strings.Cut(value, " ")
	converted := NativePathMounts(m, word)
	if !hasRest {
		return converted
	}
	return converted + " " + rest
}

// nativeGoFlags converts only the module-file path inside GOFLAGS, in both
// the "-modfile=PATH" and spaced "-modfile PATH" forms that `go` accepts.
// Every other flag is passed through untouched, since GOFLAGS can hold
// anything and guessing at the rest risks corrupting a flag's value.
func nativeGoFlags(m *Mounts, value string) string {
	fields := strings.Split(value, " ")
	changed := false
	for i := 0; i < len(fields); i++ {
		switch {
		case strings.HasPrefix(fields[i], "-modfile="):
			path := fields[i][len("-modfile="):]
			if converted := NativePathMounts(m, path); converted != path {
				fields[i] = "-modfile=" + converted
				changed = true
			}
		case fields[i] == "-modfile" && i+1 < len(fields):
			if converted := NativePathMounts(m, fields[i+1]); converted != fields[i+1] {
				fields[i+1] = converted
				changed = true
			}
			i++
		}
	}
	if !changed {
		return value
	}
	return strings.Join(fields, " ")
}
