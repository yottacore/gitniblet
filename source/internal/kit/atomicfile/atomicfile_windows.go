//	Copyright (c) 2026 Bubbles
//	Licensed under The MIT License (MIT). Full text at:
//		https://mit-license.org/
//	SPDX-License-Identifier: MIT

//go:build windows

package atomicfile

import (
	"errors"
	"syscall"
)

// errSharingViolation is ERROR_SHARING_VIOLATION, which syscall doesn't name.
const errSharingViolation syscall.Errno = 32

// renameBusy says whether a rename failed on a file that's open elsewhere: a
// reader that didn't allow delete sharing gives access denied, and a virus
// scanner on the temp gives a sharing violation. Both let go soon. A real
// access refusal costs the retries too, then fails the same.
var renameBusy = func(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, errSharingViolation)
}
