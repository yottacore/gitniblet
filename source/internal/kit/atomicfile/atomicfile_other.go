//	Copyright (c) 2026 Bubbles
//	Licensed under The MIT License (MIT). Full text at:
//		https://mit-license.org/
//	SPDX-License-Identifier: MIT

//go:build !windows

package atomicfile

// renameBusy is never true here, since an open file doesn't stop a rename over
// it.
var renameBusy = func(error) bool { return false }
