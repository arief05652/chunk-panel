package web

import (
	"context"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/arief05652/chunk-panel/internal/store"
)

const maxBandwidthLimitMB = 10485760

// bandwidthView hanya dipakai halaman admin; user tidak melihat pemakaian bandwidth.
type bandwidthView struct {
	In         string
	Out        string
	Total      string
	TotalBytes int64
	LimitMB    int
	Over       bool
}

func bandwidthViewFor(u store.User, usage store.BandwidthUsage) bandwidthView {
	total := usage.BytesIn + usage.BytesOut
	v := bandwidthView{
		In:         formatBytes(usage.BytesIn),
		Out:        formatBytes(usage.BytesOut),
		Total:      formatBytes(total),
		TotalBytes: total,
		LimitMB:    u.BandwidthLimitMB,
	}
	v.Over = u.BandwidthLimitMB > 0 && total > int64(u.BandwidthLimitMB)<<20
	return v
}

type countingReader struct {
	r io.ReadCloser
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (c *countingReader) Close() error {
	if c.r == nil {
		return nil
	}
	return c.r.Close()
}

type trafficWriter struct {
	http.ResponseWriter
	written int64
}

func (t *trafficWriter) Write(p []byte) (int, error) {
	n, err := t.ResponseWriter.Write(p)
	t.written += int64(n)
	return n, err
}

func (t *trafficWriter) Unwrap() http.ResponseWriter {
	return t.ResponseWriter
}

func (t *trafficWriter) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) recordSiteTraffic(userID, bytesIn, bytesOut int64) {
	if bytesIn <= 0 && bytesOut <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.store.AddBandwidthUsage(ctx, userID, bytesIn, bytesOut); err != nil {
		log.Printf("catat bandwidth user %d: %v", userID, err)
	}
}
