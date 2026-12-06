//	Copyright (c) 2026 Bubbles
//	Licensed under The MIT License (MIT). Full text at:
//		https://mit-license.org/
//	SPDX-License-Identifier: MIT

// Package buildinfo makes a program's version line from what its build
// stamped: the version, and the source commit's time in unix seconds. The
// build number is the whole minutes from 2000-01-01 UTC to that commit, in
// lowercase Crockford base 32, so one commit always builds to one number. It
// stays 5 characters until 2063.
//
// The stamped vars stay in each program, where -ldflags -X can reach them, and
// get passed in here.
package buildinfo

import (
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

// 2000-01-01T00:00:00Z in unix seconds.
const y2k = 946684800

// No i, l, o, or u, so a build number read aloud or retyped comes back the same.
const crockford = "0123456789abcdefghjkmnpqrstvwxyz"

// BuildNumber is t as whole minutes since 2000-01-01 UTC, in lowercase
// Crockford base 32. Any time before 2000, the zero time included, gives "",
// which callers show as no build number at all, never as "0".
func BuildNumber(t time.Time) string {
	secs := t.Unix()
	if secs < y2k {
		return ""
	}
	n := (secs - y2k) / 60
	if n == 0 {
		return "0"
	}
	var b [13]byte
	i := len(b)
	for ; n > 0; n /= 32 {
		i--
		b[i] = crockford[n%32]
	}
	return string(b[i:])
}

// Epoch reads a stamp of unix seconds. An empty, unreadable, or pre-2000 stamp
// is false, the same as no stamp.
func Epoch(stamp string) (time.Time, bool) {
	secs, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || secs < y2k {
		return time.Time{}, false
	}
	return time.Unix(secs, 0), true
}

// VCSTime is the commit time Go records for a build made in a checkout. A
// test binary has none, and nor does a build from a source tarball. A time
// before 2000 is false, as Epoch's is, so a plain go build of such a commit
// reads the same as an unstamped build.
func VCSTime(info *debug.BuildInfo) (time.Time, bool) {
	if info == nil {
		return time.Time{}, false
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.time" {
			t, err := time.Parse(time.RFC3339, s.Value)
			if err != nil || t.Unix() < y2k {
				return time.Time{}, false
			}
			return t, true
		}
	}
	return time.Time{}, false
}

// CommitTime is the stamped commit time, else the one Go recorded in info,
// which is what debug.ReadBuildInfo gives.
func CommitTime(stamp string, info *debug.BuildInfo) (time.Time, bool) {
	if t, ok := Epoch(stamp); ok {
		return t, true
	}
	return VCSTime(info)
}

// IsRelease says whether version is a release tag's own: X.Y.Z, then
// optionally a - or . and any run of letters, digits, dots, and dashes. The
// leading v is optional. A version that starts 0.0.0 isn't one, and nor is one
// that ends in what git describe adds past a tag, -3-gabc1234 or -dirty.
func IsRelease(version string) bool {
	v := strings.TrimPrefix(version, "v")
	if strings.HasPrefix(v, "0.0.0") || describeTail(v) {
		return false
	}
	rest := v
	for part := 0; part < 3; part++ {
		if part > 0 {
			if rest == "" || rest[0] != '.' {
				return false
			}
			rest = rest[1:]
		}
		n := 0
		for n < len(rest) && isDigit(rest[n]) {
			n++
		}
		if n == 0 {
			return false
		}
		rest = rest[n:]
	}
	if rest == "" {
		return true
	}
	if (rest[0] != '-' && rest[0] != '.') || len(rest) == 1 {
		return false
	}
	for i := 1; i < len(rest); i++ {
		c := rest[i]
		if !isDigit(c) && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

// describeTail says whether v ends in -dirty, or in -<count>-g<hash> with a
// lowercase hex hash of 4 or more.
func describeTail(v string) bool {
	if strings.HasSuffix(v, "-dirty") {
		return true
	}
	hash := trailing(v, isHex)
	if hash < 4 {
		return false
	}
	v, ok := strings.CutSuffix(v[:len(v)-hash], "-g")
	if !ok {
		return false
	}
	count := trailing(v, isDigit)
	return count > 0 && strings.HasSuffix(v[:len(v)-count], "-")
}

// trailing counts the bytes at the end of s that in takes.
func trailing(s string, in func(byte) bool) int {
	n := 0
	for n < len(s) && in(s[len(s)-1-n]) {
		n++
	}
	return n
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHex(c byte) bool { return isDigit(c) || (c >= 'a' && c <= 'f') }

// WithV puts a v in front of a version that starts major.minor. Anything else,
// such as the bare hash git describe gives with no tag behind it, comes back
// as it was.
func WithV(version string) string {
	v := strings.TrimPrefix(version, "v")
	major, rest, ok := strings.Cut(v, ".")
	if !ok || !digits(major) || rest == "" || rest[0] < '0' || rest[0] > '9' {
		return version
	}
	return "v" + v
}

// Day is t's date in loc, usually time.Local, since a build reads as the
// viewer's own day.
func Day(t time.Time, loc *time.Location) string {
	return t.In(loc).Format("2006-01-02")
}

// Line puts a version line together: "<program> <version> build <number>
// (<day>)". An empty program, number, or day leaves its part out. version goes
// in as given, and WithV is there for a caller that wants the v added.
func Line(program, version, number, day string) string {
	s := version
	if program != "" {
		s = program + " " + version
	}
	if number != "" {
		s += " build " + number
	}
	if day != "" {
		s += " (" + day + ")"
	}
	return s
}

// Text is the usual version line for a build whose commit time is t. ok is
// false when nothing gave a time, and then the line has no build part. A build
// that isn't a release adds t's day in loc.
func Text(program, version string, t time.Time, ok, release bool, loc *time.Location) string {
	if !ok {
		return Line(program, version, "", "")
	}
	day := ""
	if !release {
		day = Day(t, loc)
	}
	return Line(program, version, BuildNumber(t), day)
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}
