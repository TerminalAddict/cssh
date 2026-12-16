package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// Serialize installs and self-updates without leaving lock files behind.
// Other users must not be able to replace the executable or its staging area.
func lockBin(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil && !trustedDir(st) {
		err = fmt.Errorf("choose a trusted installation directory without group or other write access: %s", dir)
	}
	if err == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot lock %s for installation or update: %w", dir, err)
	}
	return f, nil
}

func trustedDir(st os.FileInfo) bool {
	owner := st.Sys().(*syscall.Stat_t).Uid
	return st.IsDir() && (owner == 0 || owner == uint32(os.Geteuid())) && st.Mode().Perm()&0022 == 0
}

// Build complete files inside private sibling directories. Link publishes
// atomically without replacing an existing destination, even a dangling symlink.
// Keep the staged links alive until the batch finishes so that a rollback
// cannot confuse a reused inode with one of our files.
type stagedFile struct {
	src, dest       string
	info, directory os.FileInfo
}
type fileBatch []stagedFile

func (b *fileBatch) add(dest string, create func(string) error) error {
	parent := filepath.Dir(dest)
	dir, err := os.MkdirTemp(parent, ".cssh-stage-")
	if err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil || !trustedDir(st) || st.Mode().Perm()&0077 != 0 {
		return errors.New("cannot verify private staging directory")
	}
	src := filepath.Join(dir, "new")
	*b = append(*b, stagedFile{src: src, dest: dest, directory: st})
	if err := create(src); err != nil {
		return err
	}
	if current, err := os.Lstat(dir); err != nil || !os.SameFile(current, st) {
		return errors.New("staging directory changed while writing")
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	(*b)[len(*b)-1].info = info
	return nil
}

func (b *fileBatch) clean() {
	for _, file := range *b {
		dir := filepath.Dir(file.src)
		if st, err := os.Lstat(dir); err == nil && os.SameFile(st, file.directory) {
			// Never recursively remove a directory at a previously checked name.
			if info, err := os.Lstat(file.src); err == nil && (file.info == nil || os.SameFile(info, file.info)) {
				os.Remove(file.src)
			}
			os.Remove(dir)
		}
	}
}

func (file stagedFile) publish() error {
	st, err := os.Lstat(file.src)
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(st, file.info) {
		return errors.New("staged file changed before publication")
	}
	return os.Link(file.src, file.dest)
}

func (b fileBatch) publish() error {
	for i, file := range b {
		if err := file.publish(); err != nil {
			for _, prev := range b[:i] {
				if current, statErr := os.Lstat(prev.dest); statErr == nil && os.SameFile(current, prev.info) {
					err = errors.Join(err, os.Remove(prev.dest))
				}
			}
			return err
		}
	}
	return nil
}

func (b *fileBatch) addFile(path string, src io.Reader, mode os.FileMode) error {
	return b.add(path, func(tmp string) error {
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, src)
		return errors.Join(err, f.Close())
	})
}

func writeNew(path string, src io.Reader, mode os.FileMode) error {
	var files fileBatch
	defer files.clean()
	if err := files.addFile(path, src, mode); err != nil {
		return err
	}
	return files.publish()
}
