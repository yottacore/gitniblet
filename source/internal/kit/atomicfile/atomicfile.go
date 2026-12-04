//	Copyright (c) 2026 Bubbles
//	Licensed under The MIT License (MIT). Full text at:
//		https://mit-license.org/
//	SPDX-License-Identifier: MIT

// Package atomicfile writes a file whole or not at all. The content goes to a
// synced temp file beside the target, which a rename then puts in place. A
// crash, a full disk, or a failed write leaves the old file and never a short
// one.
//
// A symlink at the path is written through: the file it names is replaced, and
// the link stays a link. A link to nothing is an error rather than a guess.
package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"unicode/utf8"
)

// tempNameBytes caps how much of the target's name the temp file keeps, cut
// where a character starts, so a long name doesn't push the temp's past the
// 255 bytes most filesystems allow.
const tempNameBytes = 64

// tempSeq tells apart the temp files one process makes at once. The exclusive
// create still catches a clash with one left behind by an earlier process.
var tempSeq atomic.Uint64

// linkFile is os.Link, swapped by the kit's own tests to reach CreateNew's
// fallback.
var linkFile = os.Link

// WriteFile is os.WriteFile, whole or not at all. perm is a new file's mode
// before the umask, as there. The file being replaced doesn't lend its mode.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	return Write(path, perm, func(f *os.File) error {
		_, err := f.Write(data)
		return err
	})
}

// Write is WriteFile for content that streams. fill writes it to f, and leaves
// closing it to Write.
func Write(path string, perm fs.FileMode, fill func(f *os.File) error) error {
	tmp, err := Stage(path, perm, fill)
	if err != nil {
		return err
	}
	return Commit(tmp, path)
}

// Stage writes a synced temp file beside path and returns its name for Commit,
// so several files can all be written before any of them goes in. A temp that
// never gets committed is the caller's to remove.
func Stage(path string, perm fs.FileMode, fill func(f *os.File) error) (string, error) {
	target, err := resolve(path)
	if err != nil {
		return "", err
	}
	return stage(path, target, perm, fill)
}

// Commit renames a temp file from Stage over path, then syncs the folder so
// the rename outlasts a power cut. A failed rename removes the temp.
func Commit(tmp, path string) error {
	target, err := resolve(path)
	if err == nil {
		err = os.Rename(tmp, target)
	}
	if err != nil {
		_ = os.Remove(tmp) // the rename's error is the one to report
		return err
	}
	SyncDir(filepath.Dir(target))
	return nil
}

// CreateNew writes data to path only when nothing is there yet, a dangling
// link included. Otherwise its error is fs.ErrExist, worded as an exclusive
// open's would be, so it names path and not a temp file.
//
// The data is synced under a temp name and hard-linked into place, so the name
// never holds part of it, and of two creates at once exactly one wins. Where
// hard links don't work, the file is made in place with an exclusive create
// instead, and there a crash part way can leave part of it.
func CreateNew(path string, data []byte, perm fs.FileMode) error {
	write := func(f *os.File) error {
		_, err := f.Write(data)
		return err
	}
	tmp, err := stage(path, path, perm, write)
	if err != nil {
		return err
	}
	lerr := linkFile(tmp, path)
	// After a link, tmp is a second name for the file, and after a failed one
	// it's the only name. It goes either way, and one left behind is no reason
	// to fail a create that worked.
	_ = os.Remove(tmp)
	if lerr == nil {
		SyncDir(filepath.Dir(path))
		return nil
	}
	var le *os.LinkError
	if errors.As(lerr, &le) && errors.Is(le.Err, fs.ErrExist) {
		return &fs.PathError{Op: "open", Path: path, Err: le.Err}
	}
	if errors.Is(lerr, fs.ErrExist) {
		return lerr
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) // #nosec G304 -- the caller's own path
	if err != nil {
		return err
	}
	if err := finish(f, write); err != nil {
		_ = os.Remove(path) // ours, made just above, and only part written
		return err
	}
	SyncDir(filepath.Dir(path))
	return nil
}

// SyncDir fsyncs a folder, so a rename or a new name in it is on disk too.
// Best effort: Windows has no folder fsync, and a filesystem that refuses one
// is no reason to fail a write that already went through.
func SyncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	d, err := os.Open(dir) // #nosec G304 -- the folder of the caller's own path
	if err != nil {
		return
	}
	_ = d.Sync()  // best effort, as SyncDir says
	_ = d.Close() // opened to sync, nothing written through it
}

// resolve follows a symlink at path to the file it names, so the rename lands
// there and not on the link. Anything else, nothing at all included, is path
// itself.
func resolve(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return path, nil
	}
	return filepath.EvalSymlinks(path)
}

// stage makes and fills the temp beside target. An error names path, the name
// the caller knows, rather than the temp's.
func stage(path, target string, perm fs.FileMode, fill func(f *os.File) error) (string, error) {
	dir, base := filepath.Split(target)
	if len(base) > tempNameBytes {
		cut := tempNameBytes
		for cut > 0 && !utf8.RuneStart(base[cut]) {
			cut--
		}
		base = base[:cut]
	}
	prefix := filepath.Join(dir, "."+base+"."+strconv.Itoa(os.Getpid())+"-")
	var f *os.File
	var err error
	for attempt := 0; attempt < 8; attempt++ {
		f, err = os.OpenFile(prefix+strconv.FormatUint(tempSeq.Add(1), 36)+".tmp", os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) // #nosec G304 -- beside the caller's own path
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			return "", &fs.PathError{Op: pe.Op, Path: path, Err: pe.Err}
		}
		return "", err
	}
	if err := finish(f, fill); err != nil {
		_ = os.Remove(f.Name()) // the write's error is the one to report
		return "", err
	}
	return f.Name(), nil
}

// finish fills f, syncs it, and closes it, keeping the first error.
func finish(f *os.File, fill func(f *os.File) error) error {
	err := fill(f)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
