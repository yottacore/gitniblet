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
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// tempNameBytes caps how much of the target's name the temp file keeps, cut
// where a character starts, so a long name doesn't push the temp's past the
// 255 bytes most filesystems allow.
const tempNameBytes = 64

// tempSeq tells apart the temp files one process makes at once.
var tempSeq atomic.Uint64

// linkFile is os.Link, swapped by the kit's own tests to reach CreateNew's
// fallback.
var linkFile = os.Link

// renameFile and pause are os.Rename and time.Sleep, swapped by the kit's own
// tests to reach the retry in rename.
var (
	renameFile = os.Rename
	pause      = time.Sleep
)

// WriteFile is os.WriteFile, whole or not at all. perm is a new file's mode
// before the umask, as there. A file being replaced keeps its own mode. One
// without its owner write bit is refused with fs.ErrPermission and left alone,
// since making a file read-only is how a user freezes it.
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
// never gets committed is the caller's to remove. The mode and read-only rules
// are WriteFile's, checked here so a refused file stages nothing.
func Stage(path string, perm fs.FileMode, fill func(f *os.File) error) (string, error) {
	target, err := resolve(path)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(target)
	if err != nil || !fi.Mode().IsRegular() {
		// Nothing there, or a folder the rename will trip on. The temp's own
		// open reports any real trouble.
		return stage(path, target, perm, fill)
	}
	if fi.Mode()&0o200 == 0 {
		return "", &fs.PathError{Op: "open", Path: path, Err: fs.ErrPermission}
	}
	mode := fi.Mode().Perm()
	return stage(path, target, mode, func(f *os.File) error {
		// The umask trimmed the create's mode. Windows has only a read-only
		// bit, and a read-only file never gets this far.
		if runtime.GOOS != "windows" {
			if err := f.Chmod(mode); err != nil {
				return err
			}
		}
		return fill(f)
	})
}

// Commit renames a temp file from Stage over path, then syncs the folder so
// the rename outlasts a power cut. A failed rename removes the temp. Windows
// won't rename over a file another process has open without delete sharing,
// as os.Open opens one, so there a busy target gets about a second of retries
// first.
func Commit(tmp, path string) error {
	target, err := resolve(path)
	if err == nil {
		err = rename(tmp, target)
	}
	if err != nil {
		_ = os.Remove(tmp) // the rename's error is the one to report
		var le *os.LinkError
		if errors.As(err, &le) {
			err = &fs.PathError{Op: le.Op, Path: path, Err: le.Err}
		}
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
	target, err := filepath.EvalSymlinks(path)
	var pe *fs.PathError
	if err != nil && !errors.As(err, &pe) {
		return "", &fs.PathError{Op: "open", Path: path, Err: err} // a link loop's error names no file
	}
	return target, err
}

// rename is os.Rename, tried again while renameBusy says another process has
// a file open. The waits double from 8ms, about a second in all.
func rename(oldpath, newpath string) error {
	err := renameFile(oldpath, newpath)
	for wait := 8 * time.Millisecond; err != nil && renameBusy(err) && wait <= 512*time.Millisecond; wait *= 2 {
		pause(wait)
		err = renameFile(oldpath, newpath)
	}
	return err
}

// stage makes and fills the temp beside target. Its errors name path, the name
// the caller knows, since the temp is gone by the time anyone reads them.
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
	var name string
	var err error
	for attempt := 0; attempt < 8; attempt++ {
		name = prefix + tempTag() + ".tmp"
		f, err = os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) // #nosec G304 -- beside the caller's own path
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return "", named(err, name, path)
	}
	if err := finish(f, fill); err != nil {
		_ = os.Remove(name) // the write's error is the one to report
		return "", named(err, name, path)
	}
	return name, nil
}

// tempTag is the next count and 4 random bytes. The count alone repeats for a
// run that gets the same pid, as PID 1 in a container does, and 8 temps left
// by crashed runs would then block every write.
func tempTag() string {
	var b [4]byte
	_, _ = rand.Read(b[:]) // never fails since Go 1.24, and before that the count still differs
	return strconv.FormatUint(tempSeq.Add(1), 36) + "-" + hex.EncodeToString(b[:])
}

// named puts path in place of the temp's name in err's PathError. Only this
// call has that error, since the temp's name is new. Text a fill already
// wrapped around it keeps the temp's name.
func named(err error, tmp, path string) error {
	var pe *fs.PathError
	if errors.As(err, &pe) && pe.Path == tmp {
		pe.Path = path
	}
	return err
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
