package sftpserver

import (
	"errors"
	"io"
	"math"
	"os"
	"syscall"
	"time"

	psftp "github.com/pkg/sftp"

	"github.com/arief05652/chunk-panel/internal/files"
)

func newRequestServer(rwc io.ReadWriteCloser, h *userHandlers) *psftp.RequestServer {
	return psftp.NewRequestServer(rwc, psftp.Handlers{
		FileGet:  h,
		FilePut:  h,
		FileCmd:  h,
		FileList: h,
	})
}

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, files.ErrQuota):
		return syscall.ENOSPC
	case errors.Is(err, files.ErrIsDir):
		return syscall.EISDIR
	case errors.Is(err, files.ErrNotDir):
		return syscall.ENOTDIR
	case errors.Is(err, files.ErrInvalidPath), errors.Is(err, files.ErrInvalidName):
		return syscall.EINVAL
	case errors.Is(err, files.ErrTooLarge):
		return syscall.EFBIG
	default:
		return err
	}
}

type userHandlers struct {
	username string
	quotaMB  int
	mgr      *files.Manager
}

func (h *userHandlers) Fileread(r *psftp.Request) (io.ReaderAt, error) {
	flags := r.Pflags()
	if !flags.Read {
		return nil, os.ErrInvalid
	}
	f, err := h.mgr.OpenRead(h.username, r.Filepath)
	if err != nil {
		return nil, mapErr(err)
	}
	return f, nil
}

func (h *userHandlers) Filewrite(r *psftp.Request) (io.WriterAt, error) {
	flags := r.Pflags()
	if !flags.Write && !flags.Append && !flags.Creat && !flags.Trunc {
		return nil, os.ErrInvalid
	}
	w, err := h.mgr.OpenWrite(h.username, r.Filepath, files.OpenFlags{
		Read:   flags.Read,
		Write:  flags.Write,
		Append: flags.Append,
		Creat:  flags.Creat,
		Trunc:  flags.Trunc,
		Excl:   flags.Excl,
	}, h.quotaMB)
	if err != nil {
		return nil, mapErr(err)
	}
	return w, nil
}

func (h *userHandlers) OpenFile(r *psftp.Request) (psftp.WriterAtReaderAt, error) {
	flags := r.Pflags()
	if !flags.Read || (!flags.Write && !flags.Append && !flags.Creat && !flags.Trunc) {
		return nil, os.ErrInvalid
	}
	w, err := h.mgr.OpenWrite(h.username, r.Filepath, files.OpenFlags{
		Read:   flags.Read,
		Write:  flags.Write,
		Append: flags.Append,
		Creat:  flags.Creat,
		Trunc:  flags.Trunc,
		Excl:   flags.Excl,
	}, h.quotaMB)
	if err != nil {
		return nil, mapErr(err)
	}
	rw, ok := w.(psftp.WriterAtReaderAt)
	if !ok {
		if closer, ok := w.(io.Closer); ok {
			closer.Close()
		}
		return nil, os.ErrInvalid
	}
	return rw, nil
}

func (h *userHandlers) Filecmd(r *psftp.Request) error {
	switch r.Method {
	case "Setstat":
		attrFlags := r.AttrFlags()
		attrs := r.Attributes()
		if attrs == nil {
			return nil
		}
		if attrFlags.Size {
			if attrs.Size > math.MaxInt64 {
				return syscall.EFBIG
			}
			if err := h.mgr.Truncate(h.username, r.Filepath, int64(attrs.Size), h.quotaMB); err != nil {
				return mapErr(err)
			}
		}
		if attrFlags.Permissions {
			if err := h.mgr.Chmod(h.username, r.Filepath, attrs.FileMode()); err != nil {
				return mapErr(err)
			}
		}
		return nil
	case "Rename", "PosixRename":
		return mapErr(h.mgr.Rename(h.username, r.Filepath, r.Target))
	case "Mkdir":
		return mapErr(h.mgr.Mkdir(h.username, r.Filepath))
	case "Rmdir", "Remove":
		return mapErr(h.mgr.Remove(h.username, r.Filepath, false))
	default:
		return psftp.ErrSSHFxOpUnsupported
	}
}

func (h *userHandlers) PosixRename(r *psftp.Request) error {
	return mapErr(h.mgr.Rename(h.username, r.Filepath, r.Target))
}

func (h *userHandlers) Filelist(r *psftp.Request) (psftp.ListerAt, error) {
	switch r.Method {
	case "List":
		entries, err := h.mgr.List(h.username, r.Filepath)
		if err != nil {
			return nil, mapErr(err)
		}
		infos := make([]os.FileInfo, 0, len(entries))
		for _, entry := range entries {
			infos = append(infos, entryInfo{entry: entry})
		}
		return listerAt(infos), nil
	case "Stat", "Lstat":
		var info os.FileInfo
		var err error
		if r.Method == "Lstat" {
			info, err = h.mgr.Lstat(h.username, r.Filepath)
		} else {
			info, err = h.mgr.Stat(h.username, r.Filepath)
		}
		if err != nil {
			return nil, mapErr(err)
		}
		return listerAt{info}, nil
	default:
		return nil, os.ErrInvalid
	}
}

func (h *userHandlers) Readlink(p string) (string, error) {
	link, err := h.mgr.Readlink(h.username, p)
	if err != nil {
		return "", mapErr(err)
	}
	return link, nil
}

type entryInfo struct {
	entry files.Entry
}

func (i entryInfo) Name() string       { return i.entry.Name }
func (i entryInfo) Size() int64        { return i.entry.Size }
func (i entryInfo) Mode() os.FileMode  { return i.entry.Mode }
func (i entryInfo) ModTime() time.Time { return i.entry.ModTime }
func (i entryInfo) IsDir() bool        { return i.entry.IsDir }
func (i entryInfo) Sys() any           { return nil }
func (i entryInfo) Uid() uint32        { return uint32(i.entry.UID) }
func (i entryInfo) Gid() uint32        { return uint32(i.entry.GID) }

type listerAt []os.FileInfo

func (l listerAt) ListAt(out []os.FileInfo, offset int64) (int, error) {
	if offset < 0 {
		return 0, syscall.EINVAL
	}
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(out, l[offset:])
	if offset+int64(n) >= int64(len(l)) {
		return n, io.EOF
	}
	return n, nil
}
