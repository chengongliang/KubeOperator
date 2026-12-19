package version

import (
	"fmt"
	"strconv"
	"strings"
)

// Parsed represents a Kubernetes / component semantic version with optional -koN revision.
type Parsed struct {
	Major int
	Minor int
	Patch int
	KoRev int
}

// StripSuffix removes any "-..." suffix (e.g. "v1.22.16-ko1" -> "v1.22.16").
func StripSuffix(v string) string {
	v = strings.TrimSpace(v)
	if idx := strings.Index(v, "-"); idx >= 0 {
		return v[:idx]
	}
	return v
}

// Parse safely parses versions like "v1.22.16-ko1", "1.20.9", "v1.22", "20.10.12".
func Parse(raw string) (Parsed, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Parsed{}, false
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")

	var koRev int
	if idx := strings.Index(s, "-"); idx >= 0 {
		suffix := s[idx+1:]
		s = s[:idx]
		if strings.HasPrefix(suffix, "ko") {
			if n, err := strconv.Atoi(strings.TrimPrefix(suffix, "ko")); err == nil {
				koRev = n
			}
		}
	}

	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return Parsed{}, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return Parsed{}, false
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return Parsed{}, false
	}
	patch := 0
	if len(parts) >= 3 && parts[2] != "" {
		p, err := strconv.Atoi(parts[2])
		if err != nil {
			return Parsed{}, false
		}
		patch = p
	}
	return Parsed{
		Major: major,
		Minor: minor,
		Patch: patch,
		KoRev: koRev,
	}, true
}

// Compare compares two version strings, returning 1 if v1 > v2, -1 if v1 < v2, and 0 if equal or unparseable.
func Compare(v1, v2 string) int {
	p1, ok1 := Parse(v1)
	p2, ok2 := Parse(v2)
	if !ok1 || !ok2 {
		return 0
	}
	if p1.Major != p2.Major {
		if p1.Major > p2.Major {
			return 1
		}
		return -1
	}
	if p1.Minor != p2.Minor {
		if p1.Minor > p2.Minor {
			return 1
		}
		return -1
	}
	if p1.Patch != p2.Patch {
		if p1.Patch > p2.Patch {
			return 1
		}
		return -1
	}
	if p1.KoRev != p2.KoRev {
		if p1.KoRev > p2.KoRev {
			return 1
		}
		return -1
	}
	return 0
}

// IsNewerThan returns true strictly when v1 > v2.
func IsNewerThan(v1, v2 string) bool {
	return Compare(v1, v2) > 0
}

// MinorDiff returns (to.Minor - from.Minor) if both share the same major version.
func MinorDiff(from, to string) (int, error) {
	p1, ok1 := Parse(from)
	if !ok1 {
		return 0, fmt.Errorf("invalid source version %q", from)
	}
	p2, ok2 := Parse(to)
	if !ok2 {
		return 0, fmt.Errorf("invalid target version %q", to)
	}
	if p1.Major != p2.Major {
		return 0, fmt.Errorf("cross-major upgrade from %q to %q is not supported", from, to)
	}
	return p2.Minor - p1.Minor, nil
}
