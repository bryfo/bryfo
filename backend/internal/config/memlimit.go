package config

import (
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

const cgroupV2MemoryMaxPath = "/sys/fs/cgroup/memory.max"

// ApplyRuntimeMemoryTuning sets Go runtime GOMEMLIMIT and GOGC defaults only when
// the operator has not explicitly set those environment variables.
func ApplyRuntimeMemoryTuning(defaultLimitBytes int64, defaultGCPercent int) {
	if !isEnvExplicitlySet("GOMEMLIMIT") && defaultLimitBytes > 0 {
		debug.SetMemoryLimit(defaultLimitBytes)
	}
	if !isEnvExplicitlySet("GOGC") && defaultGCPercent > 0 {
		debug.SetGCPercent(defaultGCPercent)
	}
}

// ApplyContainerMemoryLimit inspects cgroup v2 /sys/fs/cgroup/memory.max (or
// BRYFO_APP_MEM_LIMIT) and applies 85% of the detected limit via debug.SetMemoryLimit
// when GOMEMLIMIT is not explicitly set. If neither source defines a finite limit,
// fallbackBytes is applied when positive.
func ApplyContainerMemoryLimit(fallbackBytes int64) {
	if isEnvExplicitlySet("GOMEMLIMIT") {
		return
	}
	limit := resolveContainerMemoryLimitBytes(cgroupV2MemoryMaxPath, os.Getenv("BRYFO_APP_MEM_LIMIT"), fallbackBytes)
	if limit > 0 {
		debug.SetMemoryLimit(limit)
	}
}

func isEnvExplicitlySet(key string) bool {
	val, ok := os.LookupEnv(key)
	return ok && strings.TrimSpace(val) != ""
}

func resolveContainerMemoryLimitBytes(cgroupPath, envLimit string, fallbackBytes int64) int64 {
	if cgroupPath != "" {
		if raw, err := os.ReadFile(cgroupPath); err == nil {
			if n, ok := parseMemoryBytes(string(raw)); ok {
				return scale85Percent(n)
			}
		}
	}
	if n, ok := parseMemoryBytes(envLimit); ok {
		return scale85Percent(n)
	}
	if fallbackBytes > 0 {
		return fallbackBytes
	}
	return 0
}

func scale85Percent(n int64) int64 {
	if n <= 0 {
		return 0
	}
	return (n/100)*85 + ((n%100)*85)/100
}

// parseMemoryBytes parses plain byte counts and Docker/Compose-style suffixes
// (k/kb/kib, m/mb/mib, g/gb/gib, t/tb/tib; binary 1024 multiples).
// Returns (0, false) for "max", empty, zero, negative, overflowing, or invalid inputs.
func parseMemoryBytes(raw string) (int64, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "max" {
		return 0, false
	}

	split := len(s)
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			split = i
			break
		}
	}
	if split == 0 {
		return 0, false
	}
	numStr := s[:split]
	unit := strings.TrimSpace(s[split:])

	var mult int64
	switch unit {
	case "", "b":
		mult = 1
	case "k", "ki", "kb", "kib":
		mult = 1 << 10
	case "m", "mi", "mb", "mib":
		mult = 1 << 20
	case "g", "gi", "gb", "gib":
		mult = 1 << 30
	case "t", "ti", "tb", "tib":
		mult = 1 << 40
	default:
		return 0, false
	}

	val, err := strconv.ParseInt(numStr, 10, 64)
	if err != nil || val <= 0 {
		return 0, false
	}
	if val > math.MaxInt64/mult {
		return 0, false
	}
	return val * mult, true
}
