// Package version provides build metadata, semantic version parsing, and
// protocol compatibility checks across tix control-plane services, worker
// nodes, platform SPI adapters, and MyGo frontend clients.
package version

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
)

// Build-time variables injectable via -ldflags.
var (
	Version   = "0.1.0-dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)

var (
	// SPIContractVersion defines the current platform adapter SPI contract version.
	SPIContractVersion = SemVer{Major: 1, Minor: 0, Patch: 0}
	// NodeProtocolVersion defines the current control-plane <-> worker/client wire version.
	NodeProtocolVersion = SemVer{Major: 1, Minor: 0, Patch: 0}
)

// Info describes build and runtime metadata of a running binary.
type Info struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	BuildTime  string `json:"build_time"`
	GoVersion  string `json:"go_version"`
	GOOS       string `json:"goos"`
	GOARCH     string `json:"goarch"`
	SPIVersion string `json:"spi_version"`
}

// Current returns the runtime build Info snapshot.
func Current() Info {
	return Info{
		Version:    Version,
		Commit:     Commit,
		BuildTime:  BuildTime,
		GoVersion:  runtime.Version(),
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
		SPIVersion: SPIContractVersion.String(),
	}
}

// SemVer represents a parsed Semantic Version 2.0.0 value.
type SemVer struct {
	Major      int    `json:"major"`
	Minor      int    `json:"minor"`
	Patch      int    `json:"patch"`
	PreRelease string `json:"pre_release,omitempty"`
	Build      string `json:"build,omitempty"`
}

// ParseSemVer parses a semantic version string (with optional leading "v").
func ParseSemVer(raw string) (SemVer, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return SemVer{}, fmt.Errorf("version: empty semver string")
	}

	var build string
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		build = s[idx+1:]
		if build == "" {
			return SemVer{}, fmt.Errorf("version: empty build metadata in %q", raw)
		}
		s = s[:idx]
	}

	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		if pre == "" {
			return SemVer{}, fmt.Errorf("version: empty pre-release in %q", raw)
		}
		s = s[:idx]
	}

	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return SemVer{}, fmt.Errorf("version: invalid core version %q, expected MAJOR.MINOR.PATCH", raw)
	}

	nums := make([]int, 3)
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return SemVer{}, fmt.Errorf("version: invalid numeric segment %q in %q", part, raw)
		}
		v, err := strconv.Atoi(part)
		if err != nil || v < 0 {
			return SemVer{}, fmt.Errorf("version: invalid numeric segment %q in %q", part, raw)
		}
		nums[i] = v
	}

	return SemVer{
		Major:      nums[0],
		Minor:      nums[1],
		Patch:      nums[2],
		PreRelease: pre,
		Build:      build,
	}, nil
}

// String formats SemVer in canonical MAJOR.MINOR.PATCH[-PRERELEASE][+BUILD] form.
func (v SemVer) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.PreRelease != "" {
		b.WriteByte('-')
		b.WriteString(v.PreRelease)
	}
	if v.Build != "" {
		b.WriteByte('+')
		b.WriteString(v.Build)
	}
	return b.String()
}

// Compare returns -1 if v < other, 0 if v == other (ignoring build metadata per SemVer 2.0),
// or +1 if v > other.
func (v SemVer) Compare(other SemVer) int {
	if v.Major != other.Major {
		return cmpInt(v.Major, other.Major)
	}
	if v.Minor != other.Minor {
		return cmpInt(v.Minor, other.Minor)
	}
	if v.Patch != other.Patch {
		return cmpInt(v.Patch, other.Patch)
	}
	if v.PreRelease == other.PreRelease {
		return 0
	}
	// Normal version has higher precedence than a pre-release version.
	if v.PreRelease == "" {
		return 1
	}
	if other.PreRelease == "" {
		return -1
	}
	return comparePreRelease(v.PreRelease, other.PreRelease)
}

// CompatibleWith reports whether provider/peer version v satisfies required consumer contract.
// For Major >= 1, Major must match and v >= required (without pre-release mismatch).
// For 0.y.z development versions, both Major and Minor must match and Patch >= required.Patch.
func (v SemVer) CompatibleWith(required SemVer) bool {
	if v.Major != required.Major {
		return false
	}
	if v.Major == 0 {
		if v.Minor != required.Minor {
			return false
		}
		return v.Compare(required) >= 0
	}
	return v.Compare(required) >= 0
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func comparePreRelease(a, b string) int {
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	limit := len(ap)
	if len(bp) < limit {
		limit = len(bp)
	}
	for i := 0; i < limit; i++ {
		if ap[i] == bp[i] {
			continue
		}
		ai, aErr := strconv.Atoi(ap[i])
		bi, bErr := strconv.Atoi(bp[i])
		switch {
		case aErr == nil && bErr == nil:
			return cmpInt(ai, bi)
		case aErr == nil:
			// Numeric identifiers always have lower precedence than alphanumeric.
			return -1
		case bErr == nil:
			return 1
		default:
			if ap[i] < bp[i] {
				return -1
			}
			return 1
		}
	}
	return cmpInt(len(ap), len(bp))
}
