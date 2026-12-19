package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxRuntimeLogBytes = 4096

type runtimeJobState struct {
	Action     string
	Running    bool
	Done       bool
	Error      string
	Message    string
	StartedAt  time.Time
	FinishedAt time.Time
}

type runtimeJobView struct {
	Action     string
	Running    bool
	Done       bool
	Error      string
	Message    string
	StartedAt  string
	FinishedAt string
}

func (s *Server) runtimeLogPath() string {
	return filepath.Join(s.cfg.DataDir, "runtime.log")
}

func (s *Server) appendRuntimeLog(line string) {
	path := s.runtimeLogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), line)
}

func (s *Server) readRuntimeLog() string {
	f, err := os.Open(s.runtimeLogPath())
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	offset := int64(0)
	if info.Size() > maxRuntimeLogBytes {
		offset = info.Size() - maxRuntimeLogBytes
	}
	if _, err := f.Seek(offset, 0); err != nil {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRuntimeLogBytes))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (s *Server) startRuntimeJob(action string, fn func(context.Context) error) error {
	s.runtimeMu.Lock()
	if s.runtimeJob != nil && s.runtimeJob.Running {
		s.runtimeMu.Unlock()
		return errors.New("Masih ada proses runtime yang berjalan. Tunggu selesai dulu.")
	}
	job := &runtimeJobState{
		Action:    action,
		Running:   true,
		Message:   "Menjalankan " + action + "...",
		StartedAt: s.now(),
	}
	s.runtimeJob = job
	s.runtimeMu.Unlock()
	s.appendRuntimeLog("Mulai: " + action)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		err := fn(ctx)
		finished := s.now()
		s.runtimeMu.Lock()
		job.Running = false
		job.Done = true
		job.FinishedAt = finished
		if err != nil {
			job.Error = err.Error()
			job.Message = "Gagal " + action + ": " + err.Error()
		} else {
			job.Message = "Selesai: " + action
		}
		s.runtimeMu.Unlock()
		if err != nil {
			s.appendRuntimeLog("Gagal: " + action + ": " + err.Error())
		} else {
			s.appendRuntimeLog("Selesai: " + action)
		}
	}()
	return nil
}

func (s *Server) runtimeJobSnapshot() *runtimeJobView {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	if s.runtimeJob == nil {
		return nil
	}
	job := s.runtimeJob
	view := &runtimeJobView{
		Action:  job.Action,
		Running: job.Running,
		Done:    job.Done,
		Error:   job.Error,
		Message: job.Message,
	}
	if !job.StartedAt.IsZero() {
		view.StartedAt = job.StartedAt.Local().Format("02 Jan 2006 15:04:05")
	}
	if !job.FinishedAt.IsZero() {
		view.FinishedAt = job.FinishedAt.Local().Format("02 Jan 2006 15:04:05")
	}
	return view
}
