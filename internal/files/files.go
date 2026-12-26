package files

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	MaxTextBytes   int64 = 1 << 20
	MaxUploadBytes int64 = 100 << 20
	MaxZipEntries        = 25000
)

var (
	ErrInvalidPath    = errors.New("path tidak valid")
	ErrInvalidName    = errors.New("nama tidak valid")
	ErrNotDir         = errors.New("bukan direktori")
	ErrIsDir          = errors.New("adalah direktori")
	ErrNotRegular     = errors.New("bukan file biasa")
	ErrTooLarge       = errors.New("file terlalu besar")
	ErrTooManyEntries = errors.New("arsip zip terlalu banyak file")
	ErrQuota          = errors.New("kuota disk penuh")
	ErrBinary         = errors.New("file biner tidak bisa diedit")
)

// openNonBlocking membuka file biasa tanpa bisa menggantung pada FIFO/device.
func openNonBlocking(root *os.Root, rel string, flag int, perm fs.FileMode) (*os.File, error) {
	f, err := root.OpenFile(rel, flag|syscall.O_NONBLOCK, perm)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.IsDir() {
		f.Close()
		return nil, ErrIsDir
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, ErrNotRegular
	}
	return f, nil
}

type OwnerFunc func(username string) (uid, gid int, err error)

// SystemOwner mencari UID/GID OS user web_<username>.
func SystemOwner(username string) (int, int, error) {
	u, err := user.Lookup("web_" + username)
	if err != nil {
		return 0, 0, fmt.Errorf("OS user web_%s tidak ditemukan: %w", username, err)
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, 0, err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return 0, 0, err
	}
	return uid, gid, nil
}

type Entry struct {
	Name      string
	Path      string
	IsDir     bool
	IsSymlink bool
	IsZip     bool
	Size      int64
	Mode      fs.FileMode
	ModTime   time.Time
	UID       int
	GID       int
}

type OpenFlags struct {
	Read, Write, Append, Creat, Trunc, Excl bool
}

type usageCacheEntry struct {
	bytes int64
	at    time.Time
}

const usageCacheTTL = 2 * time.Second

type Manager struct {
	hostingRoot    string
	owner          OwnerFunc
	locks          sync.Map
	maxUploadBytes int64
	reservedMu     sync.Mutex
	reserved       map[string]int64
	extraUsage     func(username string) (int64, error)
	usageMu        sync.Mutex
	usageCache     map[string]usageCacheEntry
}

func NewManager(hostingRoot string, owner OwnerFunc) *Manager {
	if owner == nil {
		owner = SystemOwner
	}
	return &Manager{
		hostingRoot:    hostingRoot,
		owner:          owner,
		maxUploadBytes: MaxUploadBytes,
		reserved:       map[string]int64{},
		usageCache:     map[string]usageCacheEntry{},
	}
}

// SetExtraUsage menambahkan pemakaian di luar home user (mis. database) ke usage dan kuota.
func (m *Manager) SetExtraUsage(fn func(username string) (int64, error)) {
	m.extraUsage = fn
}

func (m *Manager) extraUsageBytes(username string) (int64, error) {
	if m.extraUsage == nil {
		return 0, nil
	}
	return m.extraUsage(username)
}

func (m *Manager) addReserved(username string, delta int64) {
	m.reservedMu.Lock()
	defer m.reservedMu.Unlock()
	next := m.reserved[username] + delta
	if next <= 0 {
		delete(m.reserved, username)
		return
	}
	m.reserved[username] = next
}

// quotaSnapshot membaca pemakaian disk dan reservasi upload SFTP aktif secara konsisten.
func (m *Manager) quotaSnapshot(root *os.Root, username string) (int64, int64, error) {
	m.reservedMu.Lock()
	defer m.reservedMu.Unlock()
	usage, err := m.cachedRootUsage(root, username)
	if err != nil {
		return 0, 0, err
	}
	extra, err := m.extraUsageBytes(username)
	if err != nil {
		return 0, 0, err
	}
	return usage + extra, m.reserved[username], nil
}

func (m *Manager) lock(username string) func() {
	v, _ := m.locks.LoadOrStore(username, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return func() {
		m.invalidateUsage(username)
		mu.Unlock()
	}
}

// cachedRootUsage menyimpan hasil walk home sebentar; ditulis ulang setelah operasi Manager.
// shortcut: tulisan langsung dari app PHP (di luar Manager) bisa terlihat basi maksimal usageCacheTTL.
func (m *Manager) cachedRootUsage(root *os.Root, username string) (int64, error) {
	m.usageMu.Lock()
	entry, ok := m.usageCache[username]
	m.usageMu.Unlock()
	if ok && time.Since(entry.at) < usageCacheTTL {
		return entry.bytes, nil
	}
	usage, err := rootUsage(root)
	if err != nil {
		return 0, err
	}
	m.usageMu.Lock()
	m.usageCache[username] = usageCacheEntry{bytes: usage, at: time.Now()}
	m.usageMu.Unlock()
	return usage, nil
}

func (m *Manager) invalidateUsage(username string) {
	m.usageMu.Lock()
	delete(m.usageCache, username)
	m.usageMu.Unlock()
}

func (m *Manager) homeDir(username string) (string, error) {
	if username == "" || username == "." || username == ".." || strings.ContainsAny(username, "/\\\x00") {
		return "", ErrInvalidPath
	}
	return filepath.Join(m.hostingRoot, username), nil
}

func (m *Manager) openRoot(username string) (*os.Root, error) {
	home, err := m.homeDir(username)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.hostingRoot, 0o755); err != nil {
		return nil, fmt.Errorf("buat hosting root: %w", err)
	}
	info, statErr := os.Lstat(home)
	created := os.IsNotExist(statErr)
	if statErr != nil && !created {
		return nil, statErr
	}
	if !created && (info.Mode()&fs.ModeSymlink != 0 || !info.IsDir()) {
		return nil, ErrInvalidPath
	}
	if created {
		if err := os.MkdirAll(home, 0o750); err != nil {
			return nil, err
		}
		uid, gid, err := m.owner(username)
		if err != nil {
			return nil, err
		}
		if err := os.Chown(home, uid, gid); err != nil {
			return nil, err
		}
	}
	return os.OpenRoot(home)
}

func (m *Manager) ownerIDs(username string) (int, int, error) {
	return m.owner(username)
}

func (m *Manager) chown(root *os.Root, rel string, uid, gid int) error {
	if rel == "." {
		return nil
	}
	return root.Chown(rel, uid, gid)
}

// CleanPath menormalkan path relatif di dalam home user dan menolak traversal.
func CleanPath(p string) (string, error) {
	if strings.ContainsRune(p, 0) {
		return "", ErrInvalidPath
	}
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return ".", nil
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", ErrInvalidPath
		}
	}
	clean := path.Clean(p)
	if clean == "" || clean == "." {
		return ".", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", ErrInvalidPath
	}
	return clean, nil
}

func ValidateName(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > 255 || strings.ContainsAny(name, "/\\\x00") {
		return ErrInvalidName
	}
	return nil
}

func rootUsage(root *os.Root) (int64, error) {
	var total int64
	err := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total, err
}

func (m *Manager) existingSize(root *os.Root, rel string) (int64, error) {
	info, err := root.Lstat(rel)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return 0, nil
	}
	if info.Mode().IsRegular() {
		return info.Size(), nil
	}
	return 0, nil
}

func (m *Manager) checkQuota(root *os.Root, username, rel string, newSize int64, quotaMB int) error {
	usage, reserved, err := m.quotaSnapshot(root, username)
	if err != nil {
		return err
	}
	old, err := m.existingSize(root, rel)
	if err != nil {
		return err
	}
	quota := int64(quotaMB) << 20
	if usage+reserved-old+newSize > quota {
		return ErrQuota
	}
	return nil
}

func tempName(dir string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	name := ".chunk-tmp-" + hex.EncodeToString(b)
	if dir == "." || dir == "" {
		return name, nil
	}
	return path.Join(dir, name), nil
}

func writeAtomic(root *os.Root, rel string, data []byte, perm fs.FileMode, uid, gid int) error {
	dir := path.Dir(rel)
	tmp, err := tempName(dir)
	if err != nil {
		return err
	}
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = f.Close()
		_ = root.Remove(tmp)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	if err := root.Chown(tmp, uid, gid); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	if err := root.Rename(tmp, rel); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return nil
}

func fileOwnerIDs(fi fs.FileInfo) (int, int) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), int(st.Gid)
	}
	return 0, 0
}

func (m *Manager) List(username, p string) ([]Entry, error) {
	rel, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	root, err := m.openRoot(username)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	if linfo, err := root.Lstat(rel); err == nil && !linfo.IsDir() && !linfo.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrNotDir
	}
	infos, err := f.Readdir(-1)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(infos))
	for _, fi := range infos {
		child := fi.Name()
		if rel != "." {
			child = path.Join(rel, fi.Name())
		}
		mode := fi.Mode()
		uid, gid := fileOwnerIDs(fi)
		entries = append(entries, Entry{
			Name:      fi.Name(),
			Path:      child,
			IsDir:     fi.IsDir(),
			IsSymlink: mode&fs.ModeSymlink != 0,
			IsZip:     !fi.IsDir() && strings.HasSuffix(strings.ToLower(fi.Name()), ".zip"),
			Size:      fi.Size(),
			Mode:      mode,
			ModTime:   fi.ModTime(),
			UID:       uid,
			GID:       gid,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

func (m *Manager) Stat(username, p string) (fs.FileInfo, error) {
	rel, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	root, err := m.openRoot(username)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Stat(rel)
}

func (m *Manager) Lstat(username, p string) (fs.FileInfo, error) {
	rel, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	root, err := m.openRoot(username)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Lstat(rel)
}

func (m *Manager) Readlink(username, p string) (string, error) {
	rel, err := CleanPath(p)
	if err != nil {
		return "", err
	}
	root, err := m.openRoot(username)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return root.Readlink(rel)
}

func (m *Manager) Usage(username string) (int64, error) {
	root, err := m.openRoot(username)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	usage, err := m.cachedRootUsage(root, username)
	if err != nil {
		return 0, err
	}
	extra, err := m.extraUsageBytes(username)
	if err != nil {
		return 0, err
	}
	return usage + extra, nil
}

func (m *Manager) Mkdir(username, p string) error {
	rel, err := CleanPath(p)
	if err != nil {
		return err
	}
	if rel == "." {
		return ErrInvalidPath
	}
	unlock := m.lock(username)
	defer unlock()
	root, err := m.openRoot(username)
	if err != nil {
		return err
	}
	defer root.Close()
	uid, gid, err := m.ownerIDs(username)
	if err != nil {
		return err
	}
	if err := root.Mkdir(rel, 0o755); err != nil {
		return err
	}
	if err := m.chown(root, rel, uid, gid); err != nil {
		_ = root.Remove(rel)
		return err
	}
	return nil
}

func (m *Manager) CreateFile(username, p string, quotaMB int) error {
	rel, err := CleanPath(p)
	if err != nil {
		return err
	}
	if rel == "." {
		return ErrInvalidPath
	}
	if err := ValidateName(path.Base(rel)); err != nil {
		return err
	}
	unlock := m.lock(username)
	defer unlock()
	root, err := m.openRoot(username)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := root.Lstat(rel); err == nil {
		return os.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := m.checkQuota(root, username, rel, 0, quotaMB); err != nil {
		return err
	}
	uid, gid, err := m.ownerIDs(username)
	if err != nil {
		return err
	}
	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(rel)
		return err
	}
	if err := m.chown(root, rel, uid, gid); err != nil {
		_ = root.Remove(rel)
		return err
	}
	return nil
}

func (m *Manager) Rename(username, oldPath, newPath string) error {
	oldRel, err := CleanPath(oldPath)
	if err != nil {
		return err
	}
	newRel, err := CleanPath(newPath)
	if err != nil {
		return err
	}
	if oldRel == "." || newRel == "." {
		return ErrInvalidPath
	}
	unlock := m.lock(username)
	defer unlock()
	root, err := m.openRoot(username)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Rename(oldRel, newRel)
}

func (m *Manager) Remove(username, p string, recursive bool) error {
	rel, err := CleanPath(p)
	if err != nil {
		return err
	}
	if rel == "." {
		return ErrInvalidPath
	}
	unlock := m.lock(username)
	defer unlock()
	root, err := m.openRoot(username)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := root.Lstat(rel); err != nil {
		return err
	}
	if recursive {
		return root.RemoveAll(rel)
	}
	return root.Remove(rel)
}

func (m *Manager) ReadText(username, p string) (string, error) {
	rel, err := CleanPath(p)
	if err != nil {
		return "", err
	}
	if rel == "." {
		return "", ErrIsDir
	}
	root, err := m.openRoot(username)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := openNonBlocking(root, rel, os.O_RDONLY, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() > MaxTextBytes {
		return "", ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxTextBytes+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > MaxTextBytes {
		return "", ErrTooLarge
	}
	if strings.IndexByte(string(data), 0) >= 0 || !utf8.Valid(data) {
		return "", ErrBinary
	}
	return string(data), nil
}

func (m *Manager) WriteText(username, p, content string, quotaMB int) error {
	rel, err := CleanPath(p)
	if err != nil {
		return err
	}
	if rel == "." {
		return ErrInvalidPath
	}
	if int64(len(content)) > MaxTextBytes {
		return ErrTooLarge
	}
	unlock := m.lock(username)
	defer unlock()
	root, err := m.openRoot(username)
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(rel); err == nil && info.IsDir() {
		return ErrIsDir
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := m.checkQuota(root, username, rel, int64(len(content)), quotaMB); err != nil {
		return err
	}
	uid, gid, err := m.ownerIDs(username)
	if err != nil {
		return err
	}
	return writeAtomic(root, rel, []byte(content), 0o644, uid, gid)
}

func (m *Manager) Upload(username, dir, filename string, r io.Reader, quotaMB int) (string, error) {
	dirRel, err := CleanPath(dir)
	if err != nil {
		return "", err
	}
	if err := ValidateName(filename); err != nil {
		return "", err
	}
	target := filename
	if dirRel != "." {
		target = path.Join(dirRel, filename)
	}
	unlock := m.lock(username)
	defer unlock()
	root, err := m.openRoot(username)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if info, err := root.Lstat(target); err == nil {
		if info.IsDir() {
			return "", ErrIsDir
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	usage, reserved, err := m.quotaSnapshot(root, username)
	if err != nil {
		return "", err
	}
	old, err := m.existingSize(root, target)
	if err != nil {
		return "", err
	}
	quota := int64(quotaMB) << 20
	remaining := quota - usage - reserved + old
	if remaining < 0 {
		remaining = 0
	}
	limit := m.maxUploadBytes
	if remaining < limit {
		limit = remaining
	}
	uid, gid, err := m.ownerIDs(username)
	if err != nil {
		return "", err
	}
	tmp, err := tempName(dirRel)
	if err != nil {
		return "", err
	}
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	cleanup := func() {
		_ = f.Close()
		_ = root.Remove(tmp)
	}
	n, copyErr := io.Copy(f, io.LimitReader(r, limit+1))
	if copyErr != nil {
		cleanup()
		return "", copyErr
	}
	if n > limit {
		cleanup()
		if limit < m.maxUploadBytes {
			return "", ErrQuota
		}
		return "", ErrTooLarge
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmp)
		return "", err
	}
	if err := root.Chown(tmp, uid, gid); err != nil {
		_ = root.Remove(tmp)
		return "", err
	}
	if err := root.Rename(tmp, target); err != nil {
		_ = root.Remove(tmp)
		return "", err
	}
	return target, nil
}

func (m *Manager) OpenRead(username, p string) (*os.File, error) {
	rel, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return nil, ErrIsDir
	}
	root, err := m.openRoot(username)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return openNonBlocking(root, rel, os.O_RDONLY, 0)
}

type quotaFile struct {
	username    string
	mgr         *Manager
	f           *os.File
	maxSize     int64
	mu          sync.Mutex
	currentSize int64
	reserved    int64
	closed      bool
}

func (q *quotaFile) releaseLocked(delta int64) {
	if delta <= 0 || q.reserved <= 0 {
		return
	}
	if delta > q.reserved {
		delta = q.reserved
	}
	q.reserved -= delta
	q.mgr.addReserved(q.username, -delta)
}

func (q *quotaFile) ReadAt(p []byte, off int64) (int, error) {
	return q.f.ReadAt(p, off)
}

func (q *quotaFile) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, syscall.EINVAL
	}
	end := off + int64(len(p))
	if end < off || end > q.maxSize {
		return 0, syscall.ENOSPC
	}
	n, err := q.f.WriteAt(p, off)
	if n > 0 {
		q.mu.Lock()
		writtenEnd := off + int64(n)
		if writtenEnd > q.currentSize {
			growth := writtenEnd - q.currentSize
			q.currentSize = writtenEnd
			q.releaseLocked(growth)
		}
		q.mu.Unlock()
	}
	return n, err
}

func (q *quotaFile) Close() error {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		q.releaseLocked(q.reserved)
	}
	q.mu.Unlock()
	return q.f.Close()
}

// OpenWrite membuka file untuk SFTP. Returned writer membatasi ukuran file sesuai kuota.
func (m *Manager) OpenWrite(username, p string, flags OpenFlags, quotaMB int) (io.WriterAt, error) {
	rel, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return nil, ErrInvalidPath
	}
	if !flags.Write && !flags.Append && !flags.Creat && !flags.Trunc && !flags.Excl {
		return nil, os.ErrInvalid
	}
	unlock := m.lock(username)
	defer unlock()
	root, err := m.openRoot(username)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if info, err := root.Lstat(rel); err == nil {
		if info.IsDir() {
			return nil, ErrIsDir
		}
		if !info.Mode().IsRegular() {
			return nil, ErrNotRegular
		}
		if flags.Creat && flags.Excl {
			return nil, os.ErrExist
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	} else if !flags.Creat {
		return nil, err
	}
	if info, err := root.Stat(rel); err == nil && info.IsDir() {
		return nil, ErrIsDir
	}
	usage, reserved, err := m.quotaSnapshot(root, username)
	if err != nil {
		return nil, err
	}
	old, err := m.existingSize(root, rel)
	if err != nil {
		return nil, err
	}
	quota := int64(quotaMB) << 20
	available := quota - usage - reserved
	if available < 0 {
		available = 0
	}
	maxSize := old + available
	currentSize := old
	reserve := available
	if flags.Trunc {
		currentSize = 0
		reserve = maxSize
	}
	uid, gid, err := m.ownerIDs(username)
	if err != nil {
		return nil, err
	}
	openFlags := os.O_WRONLY
	if flags.Read && (flags.Write || flags.Append || flags.Creat || flags.Trunc) {
		openFlags = os.O_RDWR
	} else if flags.Read {
		openFlags = os.O_RDONLY
	}
	if flags.Creat {
		openFlags |= os.O_CREATE
	}
	if flags.Trunc {
		openFlags |= os.O_TRUNC
	}
	if flags.Excl {
		openFlags |= os.O_EXCL
	}
	f, err := root.OpenFile(rel, openFlags|syscall.O_NONBLOCK, 0o644)
	if err != nil {
		return nil, err
	}
	if info, statErr := f.Stat(); statErr != nil || !info.Mode().IsRegular() {
		f.Close()
		if statErr != nil {
			return nil, statErr
		}
		return nil, ErrNotRegular
	}
	if err := root.Chown(rel, uid, gid); err != nil {
		f.Close()
		return nil, err
	}
	if reserve > 0 {
		m.addReserved(username, reserve)
	}
	return &quotaFile{
		username:    username,
		mgr:         m,
		f:           f,
		maxSize:     maxSize,
		currentSize: currentSize,
		reserved:    reserve,
	}, nil
}

func (m *Manager) Truncate(username, p string, size int64, quotaMB int) error {
	if size < 0 {
		return syscall.EINVAL
	}
	rel, err := CleanPath(p)
	if err != nil {
		return err
	}
	if rel == "." {
		return ErrInvalidPath
	}
	unlock := m.lock(username)
	defer unlock()
	root, err := m.openRoot(username)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(rel)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return ErrIsDir
	}
	if !info.Mode().IsRegular() {
		return ErrNotRegular
	}
	old := info.Size()
	usage, reserved, err := m.quotaSnapshot(root, username)
	if err != nil {
		return err
	}
	quota := int64(quotaMB) << 20
	if usage+reserved-old+size > quota {
		return ErrQuota
	}
	f, err := openNonBlocking(root, rel, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Truncate(size)
}

func (m *Manager) Chmod(username, p string, mode fs.FileMode) error {
	rel, err := CleanPath(p)
	if err != nil {
		return err
	}
	if rel == "." {
		return ErrInvalidPath
	}
	unlock := m.lock(username)
	defer unlock()
	root, err := m.openRoot(username)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Chmod(rel, mode.Perm())
}

func (m *Manager) mkdirAllOwned(root *os.Root, rel string, uid, gid int) error {
	if rel == "." || rel == "" {
		return nil
	}
	cur := ""
	for _, part := range strings.Split(rel, "/") {
		if cur == "" {
			cur = part
		} else {
			cur = path.Join(cur, part)
		}
		info, err := root.Lstat(cur)
		if err == nil {
			if info.Mode()&fs.ModeSymlink != 0 {
				return ErrInvalidPath
			}
			if !info.IsDir() {
				return ErrNotDir
			}
			continue
		}
		if !os.IsNotExist(err) {
			return err
		}
		if err := root.Mkdir(cur, 0o755); err != nil {
			return err
		}
		if err := root.Chown(cur, uid, gid); err != nil {
			return err
		}
	}
	return nil
}

func cleanZipPath(name string) (string, bool, error) {
	if strings.ContainsRune(name, 0) {
		return "", false, ErrInvalidPath
	}
	name = strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(name, "/") || (len(name) >= 2 && name[1] == ':') {
		return "", false, ErrInvalidPath
	}
	isDir := strings.HasSuffix(name, "/")
	trimmed := strings.TrimSuffix(name, "/")
	if trimmed == "" {
		return "", false, ErrInvalidPath
	}
	rel, err := CleanPath(trimmed)
	if err != nil {
		return "", false, err
	}
	if rel == "." {
		return "", false, ErrInvalidPath
	}
	return rel, isDir, nil
}

func (m *Manager) ExtractZip(username, zipPath string, quotaMB int) error {
	return m.ExtractZipTo(username, zipPath, "", quotaMB, false)
}

// ExtractZipTo mengekstrak zip ke destDir (relatif home). Jika destDir kosong,
// tujuan adalah folder tempat zip berada. stripTop membuang satu folder induk
// yang sama dari semua entri zip.
func (m *Manager) ExtractZipTo(username, zipPath, destDir string, quotaMB int, stripTop bool) error {
	zipRel, err := CleanPath(zipPath)
	if err != nil {
		return err
	}
	if zipRel == "." {
		return ErrInvalidPath
	}
	unlock := m.lock(username)
	defer unlock()
	root, err := m.openRoot(username)
	if err != nil {
		return err
	}
	defer root.Close()
	zfFile, err := openNonBlocking(root, zipRel, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer zfFile.Close()
	info, err := zfFile.Stat()
	if err != nil {
		return err
	}
	if info.IsDir() {
		return ErrIsDir
	}
	zr, err := zip.NewReader(zfFile, info.Size())
	if err != nil {
		return err
	}
	if len(zr.File) > MaxZipEntries {
		return ErrTooManyEntries
	}
	usage, reserved, err := m.quotaSnapshot(root, username)
	if err != nil {
		return err
	}
	remaining := int64(quotaMB)<<20 - usage - reserved
	if remaining < 0 {
		remaining = 0
	}
	uid, gid, err := m.ownerIDs(username)
	if err != nil {
		return err
	}
	baseDir := path.Dir(zipRel)
	if strings.TrimSpace(destDir) != "" {
		baseDir, err = CleanPath(destDir)
		if err != nil {
			return err
		}
	}
	if baseDir != "." {
		if err := m.mkdirAllOwned(root, baseDir, uid, gid); err != nil {
			return err
		}
	}

	type plannedEntry struct {
		rel   string
		isDir bool
		file  *zip.File
	}
	planned := make([]plannedEntry, 0, len(zr.File))
	commonTop := ""
	sameTop := true
	hasNested := false
	hasFile := false
	for _, zf := range zr.File {
		entryRel, isDir, err := cleanZipPath(zf.Name)
		if err != nil {
			return err
		}
		if zf.Mode()&fs.ModeSymlink != 0 {
			return ErrInvalidPath
		}
		top, _, nested := strings.Cut(entryRel, "/")
		if commonTop == "" {
			commonTop = top
		} else if top != commonTop {
			sameTop = false
		}
		if nested {
			hasNested = true
		}
		if !isDir {
			hasFile = true
		}
		planned = append(planned, plannedEntry{rel: entryRel, isDir: isDir, file: zf})
	}
	stripPrefix := ""
	if stripTop && sameTop && hasNested && hasFile {
		stripPrefix = commonTop + "/"
	}

	for _, entry := range planned {
		entryRel := entry.rel
		if stripPrefix != "" {
			if entryRel == commonTop {
				continue
			}
			entryRel = strings.TrimPrefix(entryRel, stripPrefix)
		}
		if entryRel == "" {
			continue
		}
		rel := entryRel
		if baseDir != "." {
			rel = path.Join(baseDir, entryRel)
		}
		if entry.isDir {
			if err := m.mkdirAllOwned(root, rel, uid, gid); err != nil {
				return err
			}
			continue
		}
		parent := path.Dir(rel)
		if err := m.mkdirAllOwned(root, parent, uid, gid); err != nil {
			return err
		}
		if entry.file.UncompressedSize64 > uint64(remaining) {
			return ErrQuota
		}
		rc, err := entry.file.Open()
		if err != nil {
			return err
		}
		tmp, err := tempName(parent)
		if err != nil {
			rc.Close()
			return err
		}
		out, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		cleanup := func() {
			_ = out.Close()
			_ = rc.Close()
			_ = root.Remove(tmp)
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
		rc.Close()
		if copyErr != nil {
			cleanup()
			return copyErr
		}
		if n > remaining {
			cleanup()
			return ErrQuota
		}
		if err := out.Close(); err != nil {
			_ = root.Remove(tmp)
			return err
		}
		if err := root.Chown(tmp, uid, gid); err != nil {
			_ = root.Remove(tmp)
			return err
		}
		if err := root.Rename(tmp, rel); err != nil {
			_ = root.Remove(tmp)
			return err
		}
		remaining -= n
	}
	return nil
}
