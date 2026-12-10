package version

import "testing"

func TestParseAndCompareSemVer(t *testing.T) {
	v1, err := ParseSemVer("v1.2.3-alpha.1+build.9")
	if err != nil {
		t.Fatalf("ParseSemVer unexpected error: %v", err)
	}
	if v1.Major != 1 || v1.Minor != 2 || v1.Patch != 3 || v1.PreRelease != "alpha.1" || v1.Build != "build.9" {
		t.Fatalf("unexpected parsed struct: %+v", v1)
	}
	if got := v1.String(); got != "1.2.3-alpha.1+build.9" {
		t.Fatalf("String() = %q", got)
	}

	v2, _ := ParseSemVer("1.2.3-alpha.2")
	v3, _ := ParseSemVer("1.2.3")
	v4, _ := ParseSemVer("1.3.0")
	v5, _ := ParseSemVer("2.0.0")

	if v1.Compare(v2) >= 0 {
		t.Fatalf("expected %s < %s", v1, v2)
	}
	if v2.Compare(v3) >= 0 {
		t.Fatalf("expected pre-release %s < release %s", v2, v3)
	}
	if !v4.CompatibleWith(v3) {
		t.Fatalf("expected %s to be compatible with %s", v4, v3)
	}
	if v3.CompatibleWith(v4) {
		t.Fatalf("expected %s NOT to satisfy newer minor %s", v3, v4)
	}
	if v5.CompatibleWith(v3) {
		t.Fatalf("expected major bump %s NOT compatible with %s", v5, v3)
	}

	for _, bad := range []string{"", "1.2", "01.2.3", "1.2.3-", "1.2.3+", "a.b.c"} {
		if _, err := ParseSemVer(bad); err == nil {
			t.Errorf("expected error for invalid semver %q", bad)
		}
	}
}

func TestZeroMajorCompatibility(t *testing.T) {
	req, _ := ParseSemVer("0.2.1")
	sameMinorNewer, _ := ParseSemVer("0.2.4")
	nextMinor, _ := ParseSemVer("0.3.0")

	if !sameMinorNewer.CompatibleWith(req) {
		t.Fatalf("expected 0.2.4 compatible with 0.2.1")
	}
	if nextMinor.CompatibleWith(req) {
		t.Fatalf("expected 0.3.0 incompatible with 0.2.1 under 0.x rules")
	}
}

func TestCurrentInfo(t *testing.T) {
	info := Current()
	if info.GoVersion == "" || info.GOOS == "" || info.GOARCH == "" || info.SPIVersion == "" {
		t.Fatalf("incomplete Current() info: %+v", info)
	}
}
