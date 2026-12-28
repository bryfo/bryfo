package config

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
)

func TestParseMemoryBytes(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"536870912", 536870912, true},
		{" 536870912\n", 536870912, true},
		{"1024b", 1024, true},
		{"512k", 512 << 10, true},
		{"512KB", 512 << 10, true},
		{"512KiB", 512 << 10, true},
		{"512m", 512 << 20, true},
		{"512M", 512 << 20, true},
		{"512mb", 512 << 20, true},
		{"512MiB", 512 << 20, true},
		{"1g", 1 << 30, true},
		{"2GB", 2 << 30, true},
		{"2GiB", 2 << 30, true},
		{"1t", 1 << 40, true},
		{"max", 0, false},
		{"max\n", 0, false},
		{"", 0, false},
		{"0", 0, false},
		{"-512m", 0, false},
		{"512x", 0, false},
		{"abc", 0, false},
		{"999999999t", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseMemoryBytes(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseMemoryBytes(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestResolveContainerMemoryLimitBytes(t *testing.T) {
	dir := t.TempDir()
	cgFile := filepath.Join(dir, "memory.max")
	fallback := int64(256 << 20)

	// 1. Finite cgroup v2 memory.max wins (scaled to 85%).
	if err := os.WriteFile(cgFile, []byte("1073741824\n"), 0o600); err != nil {
		t.Fatalf("write memory.max: %v", err)
	}
	wantCG := scale85Percent(1073741824)
	if got := resolveContainerMemoryLimitBytes(cgFile, "512m", fallback); got != wantCG {
		t.Fatalf("finite cgroup: got %d, want %d", got, wantCG)
	}

	// 2. "max" cgroup falls back to BRYFO_APP_MEM_LIMIT (scaled to 85%).
	if err := os.WriteFile(cgFile, []byte("max\n"), 0o600); err != nil {
		t.Fatalf("write max: %v", err)
	}
	wantEnv := scale85Percent(512 << 20)
	if got := resolveContainerMemoryLimitBytes(cgFile, "512m", fallback); got != wantEnv {
		t.Fatalf("env fallback: got %d, want %d", got, wantEnv)
	}

	// 3. Missing cgroup and empty/invalid env fall back to fallbackBytes.
	missing := filepath.Join(dir, "does-not-exist")
	if got := resolveContainerMemoryLimitBytes(missing, "", fallback); got != fallback {
		t.Fatalf("default fallback: got %d, want %d", got, fallback)
	}
	if got := resolveContainerMemoryLimitBytes(missing, "invalid", fallback); got != fallback {
		t.Fatalf("invalid env fallback: got %d, want %d", got, fallback)
	}
}

func TestApplyRuntimeMemoryTuningRespectsEnv(t *testing.T) {
	prevLimit := debug.SetMemoryLimit(-1)
	prevGC := debug.SetGCPercent(-1)
	defer func() {
		debug.SetMemoryLimit(prevLimit)
		debug.SetGCPercent(prevGC)
	}()

	// Unset env applies both defaults.
	t.Setenv("GOMEMLIMIT", "")
	t.Setenv("GOGC", "")
	ApplyRuntimeMemoryTuning(64<<20, 45)
	if got := debug.SetMemoryLimit(-1); got != 64<<20 {
		t.Fatalf("expected GOMEMLIMIT default %d, got %d", 64<<20, got)
	}
	if got := debug.SetGCPercent(-1); got != 45 {
		t.Fatalf("expected GOGC default 45, got %d", got)
	}
	debug.SetGCPercent(45)

	// Explicitly set env prevents overwriting runtime values.
	t.Setenv("GOMEMLIMIT", "128MiB")
	t.Setenv("GOGC", "100")
	ApplyRuntimeMemoryTuning(32<<20, 20)
	if got := debug.SetMemoryLimit(-1); got != 64<<20 {
		t.Fatalf("expected GOMEMLIMIT unchanged (%d) when env set, got %d", 64<<20, got)
	}
	if got := debug.SetGCPercent(-1); got != 45 {
		t.Fatalf("expected GOGC unchanged (45) when env set, got %d", got)
	}
}

func TestApplyContainerMemoryLimitRespectsGOMEMLIMIT(t *testing.T) {
	prevLimit := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(prevLimit)

	debug.SetMemoryLimit(80 << 20)
	t.Setenv("GOMEMLIMIT", "256MiB")
	t.Setenv("BRYFO_APP_MEM_LIMIT", "512m")
	ApplyContainerMemoryLimit(128 << 20)
	if got := debug.SetMemoryLimit(-1); got != 80<<20 {
		t.Fatalf("expected memory limit unchanged when GOMEMLIMIT is set, got %d", got)
	}
}
