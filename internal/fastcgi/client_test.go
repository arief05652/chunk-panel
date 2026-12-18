package fastcgi

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

type fcgiCapture struct {
	params map[string]string
	body   []byte
}

func startFakeFCGI(t *testing.T, response func(fcgiCapture) []byte, protocolStatus byte) (string, <-chan fcgiCapture) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "php.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := make(chan fcgiCapture, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				capture, err := readFCGIRequest(c)
				if err != nil {
					return
				}
				got <- capture
				out := response(capture)
				writeFCGIRecord(c, typeStdout, 1, out)
				end := make([]byte, 8)
				end[4] = protocolStatus
				writeFCGIRecord(c, typeEndRequest, 1, end)
			}(conn)
		}
	}()
	return socket, got
}

func readFCGIRequest(r io.Reader) (fcgiCapture, error) {
	var paramsBuf, body bytes.Buffer
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return fcgiCapture{}, err
		}
		typ := hdr[1]
		clen := int(binary.BigEndian.Uint16(hdr[4:6]))
		pad := int(hdr[6])
		content := make([]byte, clen)
		if _, err := io.ReadFull(r, content); err != nil {
			return fcgiCapture{}, err
		}
		if pad > 0 {
			if _, err := io.CopyN(io.Discard, r, int64(pad)); err != nil {
				return fcgiCapture{}, err
			}
		}
		switch typ {
		case typeParams:
			if clen == 0 {
				continue
			}
			paramsBuf.Write(content)
		case typeStdin:
			if clen == 0 {
				return fcgiCapture{params: decodeFCGIParams(paramsBuf.Bytes()), body: body.Bytes()}, nil
			}
			body.Write(content)
		}
	}
}

func decodeFCGIParams(data []byte) map[string]string {
	out := map[string]string{}
	readLen := func() int {
		if len(data) == 0 {
			return 0
		}
		if data[0]&0x80 == 0 {
			n := int(data[0])
			data = data[1:]
			return n
		}
		n := int(binary.BigEndian.Uint32([]byte{data[0] & 0x7f, data[1], data[2], data[3]}))
		data = data[4:]
		return n
	}
	for len(data) > 0 {
		nl := readLen()
		vl := readLen()
		if nl+vl > len(data) {
			return out
		}
		name := string(data[:nl])
		data = data[nl:]
		value := string(data[:vl])
		data = data[vl:]
		out[name] = value
	}
	return out
}

func writeFCGIRecord(w io.Writer, typ byte, id uint16, content []byte) {
	pad := (8 - len(content)%8) % 8
	hdr := []byte{1, typ, 0, 0, 0, 0, byte(pad), 0}
	binary.BigEndian.PutUint16(hdr[2:4], id)
	binary.BigEndian.PutUint16(hdr[4:6], uint16(len(content)))
	_, _ = w.Write(hdr)
	_, _ = w.Write(content)
	if pad > 0 {
		_, _ = w.Write(make([]byte, pad))
	}
}

func TestServeSendsParamsBodyAndParsesResponse(t *testing.T) {
	socket, got := startFakeFCGI(t, func(c fcgiCapture) []byte {
		if c.params["REQUEST_METHOD"] != "POST" || c.params["SCRIPT_NAME"] != "/index.php" {
			t.Errorf("params tidak sesuai: %+v", c.params)
		}
		if string(c.body) != "nama=alice" {
			t.Errorf("body = %q", c.body)
		}
		return []byte("Status: 201 Created\r\nContent-Type: text/plain\r\nX-Test: ya\r\n\r\nhalo dari php")
	}, 0)

	rec := httptest.NewRecorder()
	req := Request{
		Params: map[string]string{"REQUEST_METHOD": "POST", "SCRIPT_NAME": "/index.php"},
		Body:   bytes.NewBufferString("nama=alice"),
	}
	if err := Serve(context.Background(), socket, rec, req); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, mau 201", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "text/plain" || rec.Header().Get("X-Test") != "ya" {
		t.Fatalf("header salah: %v", rec.Header())
	}
	if rec.Body.String() != "halo dari php" {
		t.Fatalf("body = %q", rec.Body.String())
	}
	select {
	case c := <-got:
		if c.params["REQUEST_METHOD"] != "POST" {
			t.Fatalf("server menerima params salah: %+v", c.params)
		}
	default:
		t.Fatal("server tidak menerima request")
	}
}

func TestServeProtocolError(t *testing.T) {
	socket, _ := startFakeFCGI(t, func(fcgiCapture) []byte { return nil }, 1)
	rec := httptest.NewRecorder()
	err := Serve(context.Background(), socket, rec, Request{Params: map[string]string{}})
	if err == nil {
		t.Fatal("protocolStatus=1 harus menghasilkan error")
	}
}

func TestServeSocketTidakAda(t *testing.T) {
	rec := httptest.NewRecorder()
	err := Serve(context.Background(), filepath.Join(t.TempDir(), "tidak-ada.sock"), rec, Request{Params: map[string]string{}})
	if err == nil {
		t.Fatal("socket tidak ada harus error")
	}
}
