//	Copyright (c) 2026 Bubbles
//	Licensed under The MIT License (MIT). Full text at:
//		https://mit-license.org/
//	SPDX-License-Identifier: MIT

// Package leakcheck fails a package's tests when they leave a goroutine
// running. A package turns it on with a TestMain of one line:
//
//	func TestMain(m *testing.M) { leakcheck.Main(m) }
package leakcheck

import (
	"fmt"
	"os"
	"testing"

	"go.uber.org/goleak"
)

// Env turns the check off when set to anything at all, "0" included, for a
// run under a debugger or a soak that keeps workers on purpose.
const Env = "CICD_NO_LEAKCHECK"

// Main runs the tests, checks for leaks, and exits with the result.
func Main(m *testing.M, opts ...goleak.Option) {
	os.Exit(Run(m, opts...))
}

// Run is Main without the exit, for a TestMain that has cleanup to do first.
// The check, its report, and its codes are goleak.VerifyTestMain's: a leak
// turns a passing run's 0 into 1, and a failing run keeps its own code
// unchecked. A goleak.Cleanup among opts is refused with 2 before any test
// runs, since Run's return code does that job.
func Run(m *testing.M, opts ...goleak.Option) int {
	if len(opts) > 0 {
		// Find turns down a Cleanup before it looks at a goroutine, and
		// IgnoreCurrent leaves it nothing else to find.
		if err := goleak.Find(append(opts[:len(opts):len(opts)], goleak.IgnoreCurrent())...); err != nil {
			fmt.Fprintf(os.Stderr, "leakcheck: %v. Use Run's return code instead of goleak.Cleanup.\n", err)
			return 2
		}
	}
	code := m.Run()
	if code == 0 && os.Getenv(Env) == "" {
		if err := goleak.Find(opts...); err != nil {
			fmt.Fprintf(os.Stderr, "goleak: Errors on successful test run: %v\n", err)
			code = 1
		}
	}
	return code
}
