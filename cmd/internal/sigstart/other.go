//go:build !bashy_runtime_snapshot || (!linux && !darwin)

package sigstart

func Install() error { return nil }
