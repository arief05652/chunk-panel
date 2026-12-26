package sftpserver

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/arief05652/chunk-panel/internal/auth"
	"github.com/arief05652/chunk-panel/internal/files"
	"github.com/arief05652/chunk-panel/internal/store"
)

const (
	hostKeyFilename  = "ssh_host_ed25519_key"
	maxLoginAttempts = 5
	loginWindow      = 5 * time.Minute
)

// LoadOrCreateHostKey membuat atau membaca host key ed25519 di data dir.
func LoadOrCreateHostKey(dataDir string) (ssh.Signer, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("buat data dir: %w", err)
	}
	keyPath := filepath.Join(dataDir, hostKeyFilename)
	data, err := os.ReadFile(keyPath)
	if err == nil {
		signer, err := ssh.ParsePrivateKey(data)
		if err != nil {
			return nil, fmt.Errorf("parse host key %s: %w", keyPath, err)
		}
		return signer, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("baca host key: %w", err)
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("buat host key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return nil, fmt.Errorf("encode host key: %w", err)
	}
	pemBytes := pem.EncodeToMemory(block)
	tmp, err := os.CreateTemp(dataDir, ".ssh-host-key-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return nil, err
	}
	if _, err := tmp.Write(pemBytes); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, keyPath); err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(priv)
}

type loginEntry struct {
	count   int
	resetAt time.Time
}

type loginLimiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	entries map[string]*loginEntry
	now     func() time.Time
}

func newLoginLimiter(max int, window time.Duration) *loginLimiter {
	return &loginLimiter{
		max:     max,
		window:  window,
		entries: map[string]*loginEntry{},
		now:     time.Now,
	}
}

func (l *loginLimiter) key(ip, username string) string {
	return ip + "|" + username
}

func (l *loginLimiter) Allow(ip, username string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := l.key(ip, username)
	entry := l.entries[key]
	if entry == nil {
		return true
	}
	if !l.now().Before(entry.resetAt) {
		delete(l.entries, key)
		return true
	}
	return entry.count < l.max
}

func (l *loginLimiter) Fail(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	key := l.key(ip, username)
	entry := l.entries[key]
	if entry == nil || !now.Before(entry.resetAt) {
		entry = &loginEntry{resetAt: now.Add(l.window)}
		l.entries[key] = entry
	}
	entry.count++
	if len(l.entries) > 4096 {
		for k, e := range l.entries {
			if !now.Before(e.resetAt) {
				delete(l.entries, k)
			}
		}
	}
}

func (l *loginLimiter) Success(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, l.key(ip, username))
}

type Server struct {
	store     *store.Store
	files     *files.Manager
	sshConfig *ssh.ServerConfig
	limiter   *loginLimiter

	mu        sync.Mutex
	conns     map[net.Conn]struct{}
	userConns map[string]map[net.Conn]struct{}
}

func New(dataDir string, st *store.Store, fm *files.Manager) (*Server, error) {
	if st == nil || fm == nil {
		return nil, errors.New("store dan file manager wajib diisi")
	}
	signer, err := LoadOrCreateHostKey(dataDir)
	if err != nil {
		return nil, err
	}
	s := &Server{
		store:     st,
		files:     fm,
		limiter:   newLoginLimiter(maxLoginAttempts, loginWindow),
		conns:     map[net.Conn]struct{}{},
		userConns: map[string]map[net.Conn]struct{}{},
	}
	cfg := &ssh.ServerConfig{
		ServerVersion:    "SSH-2.0-ChunkPanel",
		PasswordCallback: s.authenticate,
	}
	cfg.AddHostKey(signer)
	s.sshConfig = cfg
	return s, nil
}

func remoteIP(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

func (s *Server) authenticate(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
	username := strings.ToLower(strings.TrimSpace(string(conn.User())))
	ip := remoteIP(conn.RemoteAddr().String())
	if !s.limiter.Allow(ip, username) {
		return nil, errors.New("terlalu banyak percobaan login")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	user, err := s.store.UserByUsername(ctx, username)
	if err != nil {
		auth.DummyCheckPassword(string(password))
		s.limiter.Fail(ip, username)
		return nil, errors.New("autentikasi gagal")
	}
	passwordOK := auth.CheckPassword(user.PasswordHash, string(password))
	if !passwordOK || user.Disabled {
		s.limiter.Fail(ip, username)
		return nil, errors.New("autentikasi gagal")
	}
	s.limiter.Success(ip, username)
	return &ssh.Permissions{Extensions: map[string]string{
		"username": user.Username,
		"disk_mb":  strconv.Itoa(user.DiskMB),
	}}, nil
}

func (s *Server) track(conn net.Conn) {
	s.mu.Lock()
	s.conns[conn] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) untrack(conn net.Conn) {
	s.mu.Lock()
	delete(s.conns, conn)
	s.mu.Unlock()
}

func (s *Server) registerUserConn(username string, conn net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.userConns[username] == nil {
		s.userConns[username] = map[net.Conn]struct{}{}
	}
	s.userConns[username][conn] = struct{}{}
}

func (s *Server) unregisterUserConn(username string, conn net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if set := s.userConns[username]; set != nil {
		delete(set, conn)
		if len(set) == 0 {
			delete(s.userConns, username)
		}
	}
}

// DisconnectUser menutup semua koneksi SFTP milik user, misalnya saat user dinonaktifkan.
func (s *Server) DisconnectUser(username string) {
	s.mu.Lock()
	var conns []net.Conn
	for conn := range s.userConns[username] {
		conns = append(conns, conn)
	}
	delete(s.userConns, username)
	s.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func (s *Server) closeConns() {
	s.mu.Lock()
	conns := make([]net.Conn, 0, len(s.conns))
	for conn := range s.conns {
		conns = append(conns, conn)
	}
	s.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

// Serve menerima koneksi SFTP sampai context dibatalkan atau listener error.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = ln.Close()
			s.closeConns()
		case <-stop:
		}
	}()
	var wg sync.WaitGroup
	defer func() {
		close(stop)
		_ = ln.Close()
		s.closeConns()
		wg.Wait()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		s.track(conn)
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer s.untrack(conn)
			s.handleConn(ctx, conn)
		}()
	}
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, s.sshConfig)
	if err != nil {
		return
	}
	defer sshConn.Close()
	go func() {
		for req := range reqs {
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}()

	username := sshConn.Permissions.Extensions["username"]
	quotaMB, _ := strconv.Atoi(sshConn.Permissions.Extensions["disk_mb"])
	if username == "" {
		return
	}
	s.registerUserConn(username, conn)
	defer s.unregisterUserConn(username, conn)
	for {
		select {
		case <-ctx.Done():
			return
		case newChannel, ok := <-chans:
			if !ok {
				return
			}
			if newChannel.ChannelType() != "session" {
				_ = newChannel.Reject(ssh.UnknownChannelType, "hanya session")
				continue
			}
			channel, channelReqs, err := newChannel.Accept()
			if err != nil {
				continue
			}
			go s.handleSession(ctx, channel, channelReqs, username, quotaMB)
		}
	}
}

func isSFTPSubsystem(payload []byte) bool {
	if len(payload) < 4 {
		return false
	}
	n := binary.BigEndian.Uint32(payload[:4])
	if uint64(n) > uint64(len(payload)-4) {
		return false
	}
	return string(payload[4:4+n]) == "sftp"
}

func (s *Server) handleSession(ctx context.Context, ch ssh.Channel, reqs <-chan *ssh.Request, username string, quotaMB int) {
	defer ch.Close()
	started := false
	for {
		select {
		case <-ctx.Done():
			return
		case req, ok := <-reqs:
			if !ok {
				return
			}
			if started {
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
				continue
			}
			switch req.Type {
			case "subsystem":
				if !isSFTPSubsystem(req.Payload) {
					if req.WantReply {
						_ = req.Reply(false, nil)
					}
					continue
				}
				if err := req.Reply(true, nil); err != nil {
					return
				}
				started = true
				h := &userHandlers{username: username, quotaMB: quotaMB, mgr: s.files}
				srv := newRequestServer(ch, h)
				_ = srv.Serve()
				return
			case "shell", "exec":
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
				return
			default:
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
			}
		}
	}
}
