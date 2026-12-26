package web

import (
	"net/http/httptest"
	"testing"
)

func TestRequestIPTrustsCloudflareHeaderOnlyFromLoopback(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "192.0.2.10:1234"
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	if got := requestIP(req); got != "192.0.2.10" {
		t.Fatalf("peer non-loopback = %q, mau 192.0.2.10", got)
	}
	req.RemoteAddr = "127.0.0.1:1234"
	if got := requestIP(req); got != "203.0.113.9" {
		t.Fatalf("peer loopback = %q, mau 203.0.113.9", got)
	}
}
