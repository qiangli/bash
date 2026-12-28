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
		if flag, listed := opted[strings.ToUpper(name)]; listed {
			if flag == 'l' {
				converted = NativePathList(value)
			} else {
				converted = NativePath(value)
			}
		} else if strings.EqualFold(name, "PATH") {
			converted = NativeExecPathListMounts(m, value)
		} else if strings.EqualFold(name, "TMP") || strings.EqualFold(name, "TEMP") || strings.EqualFold(name, "USERPROFILE") {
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
