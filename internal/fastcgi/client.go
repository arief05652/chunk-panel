// Package fastcgi berisi client FastCGI minimal untuk berbicara dengan PHP-FPM via Unix socket.
package fastcgi

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

const (
	fcgiVersion = 1

	typeBeginRequest = 1
	typeEndRequest   = 3
	typeParams       = 4
	typeStdin        = 5
	typeStdout       = 6
	typeStderr       = 7

	roleResponder = 1
	requestID     = 1
	maxRecordBody = 65535
	maxHeaderSize = 64 << 10
)

var ErrProtocol = errors.New("fastcgi protocol error")

type Request struct {
	Params map[string]string
	Body   io.Reader
}

// Serve mengirim request ke PHP-FPM di Unix socket dan menulis respons CGI ke w.
func Serve(ctx context.Context, socket string, w http.ResponseWriter, req Request) error {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("konek PHP-FPM %s: %w", socket, err)
	}
	defer conn.Close()

	deadline := time.Now().Add(60 * time.Second)
	if d, ok := ctx.Deadline(); ok {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	if err := writeRequest(conn, req); err != nil {
		return err
	}
	return readResponse(conn, w)
}

func writeRecord(w io.Writer, typ byte, id uint16, content []byte) error {
	if len(content) > maxRecordBody {
		return fmt.Errorf("%w: record terlalu besar (%d)", ErrProtocol, len(content))
	}
	padding := (8 - len(content)%8) % 8
	var header [8]byte
	header[0] = fcgiVersion
	header[1] = typ
	binary.BigEndian.PutUint16(header[2:4], id)
	binary.BigEndian.PutUint16(header[4:6], uint16(len(content)))
	header[6] = byte(padding)
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	if len(content) > 0 {
		if _, err := w.Write(content); err != nil {
			return err
		}
	}
	if padding > 0 {
		var pad [8]byte
		if _, err := w.Write(pad[:padding]); err != nil {
			return err
		}
	}
	return nil
}

func writeChunks(w io.Writer, typ byte, id uint16, data []byte) error {
	for len(data) > 0 {
		n := len(data)
		if n > maxRecordBody {
			n = maxRecordBody
		}
		if err := writeRecord(w, typ, id, data[:n]); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func writeLength(buf *bytes.Buffer, n int) {
	if n < 128 {
		buf.WriteByte(byte(n))
		return
	}
	buf.WriteByte(byte(n>>24) | 0x80)
	buf.WriteByte(byte(n >> 16))
	buf.WriteByte(byte(n >> 8))
	buf.WriteByte(byte(n))
}

func encodeParams(params map[string]string) []byte {
	var buf bytes.Buffer
	for name, value := range params {
		writeLength(&buf, len(name))
		writeLength(&buf, len(value))
		buf.WriteString(name)
		buf.WriteString(value)
	}
	return buf.Bytes()
}

func writeRequest(w io.Writer, req Request) error {
	var begin [8]byte
	binary.BigEndian.PutUint16(begin[0:2], roleResponder)
	if err := writeRecord(w, typeBeginRequest, requestID, begin[:]); err != nil {
		return err
	}

	params := encodeParams(req.Params)
	if err := writeChunks(w, typeParams, requestID, params); err != nil {
		return err
	}
	if err := writeRecord(w, typeParams, requestID, nil); err != nil {
		return err
	}

	if req.Body != nil {
		buf := make([]byte, 32*1024)
		for {
			n, err := req.Body.Read(buf)
			if n > 0 {
				if werr := writeChunks(w, typeStdin, requestID, buf[:n]); werr != nil {
					return werr
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return fmt.Errorf("baca body request: %w", err)
			}
		}
	}
	return writeRecord(w, typeStdin, requestID, nil)
}

func readResponse(conn net.Conn, w http.ResponseWriter) error {
	var pending []byte
	var stderr bytes.Buffer
	headerParsed := false
	status := http.StatusOK
	headers := make(http.Header)

	writeHeaders := func() {
		if !headerParsed {
			if headers.Get("Content-Type") == "" {
				headers.Set("Content-Type", "text/html; charset=UTF-8")
			}
			for name, values := range headers {
				if hopByHop(name) {
					continue
				}
				for _, value := range values {
					w.Header().Add(name, value)
				}
			}
			w.WriteHeader(status)
			headerParsed = true
		}
	}

	for {
		var header [8]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			return fmt.Errorf("%w: baca header: %w", ErrProtocol, err)
		}
		if header[0] != fcgiVersion {
			return fmt.Errorf("%w: versi record %d", ErrProtocol, header[0])
		}
		id := binary.BigEndian.Uint16(header[2:4])
		contentLen := int(binary.BigEndian.Uint16(header[4:6]))
		paddingLen := int(header[6])
		content := make([]byte, contentLen)
		if contentLen > 0 {
			if _, err := io.ReadFull(conn, content); err != nil {
				return fmt.Errorf("%w: baca isi record: %w", ErrProtocol, err)
			}
		}
		if paddingLen > 0 {
			if _, err := io.CopyN(io.Discard, conn, int64(paddingLen)); err != nil {
				return fmt.Errorf("%w: baca padding: %w", ErrProtocol, err)
			}
		}
		if id != requestID {
			continue
		}

		switch header[1] {
		case typeStdout:
			if headerParsed {
				if _, err := w.Write(content); err != nil {
					return err
				}
				continue
			}
			pending = append(pending, content...)
			if len(pending) > maxHeaderSize {
				parsedStatus, parsedHeaders, rest, ok := parseHeaders(pending)
				if !ok {
					return fmt.Errorf("%w: header respons terlalu besar", ErrProtocol)
				}
				status, headers = parsedStatus, parsedHeaders
				writeHeaders()
				if len(rest) > 0 {
					if _, err := w.Write(rest); err != nil {
						return err
					}
				}
				pending = nil
				continue
			}
			if parsedStatus, parsedHeaders, rest, ok := parseHeaders(pending); ok {
				status, headers = parsedStatus, parsedHeaders
				writeHeaders()
				if len(rest) > 0 {
					if _, err := w.Write(rest); err != nil {
						return err
					}
				}
				pending = nil
			}
		case typeStderr:
			if stderr.Len() < 4096 {
				remaining := 4096 - stderr.Len()
				if len(content) > remaining {
					content = content[:remaining]
				}
				stderr.Write(content)
			}
		case typeEndRequest:
			if len(content) < 8 {
				return fmt.Errorf("%w: END_REQUEST pendek", ErrProtocol)
			}
			appStatus := binary.BigEndian.Uint32(content[0:4])
			protocolStatus := content[4]
			if !headerParsed && len(pending) > 0 {
				writeHeaders()
				if _, err := w.Write(pending); err != nil {
					return err
				}
				pending = nil
			}
			writeHeaders()
			if protocolStatus != 0 {
				return fmt.Errorf("%w: protocolStatus=%d appStatus=%d stderr=%q",
					ErrProtocol, protocolStatus, appStatus, strings.TrimSpace(stderr.String()))
			}
			return nil
		}
	}
}

func parseHeaders(data []byte) (int, http.Header, []byte, bool) {
	idx := bytes.Index(data, []byte("\r\n\r\n"))
	sepLen := 4
	if idx < 0 {
		idx = bytes.Index(data, []byte("\n\n"))
		sepLen = 2
	}
	if idx < 0 {
		return 0, nil, nil, false
	}
	block := string(data[:idx])
	rest := data[idx+sepLen:]
	status := http.StatusOK
	headers := make(http.Header)
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if name == "" || strings.ContainsAny(name, " \t") {
			continue
		}
		if strings.EqualFold(name, "Status") {
			code := strings.Fields(value)
			if len(code) > 0 {
				if n, err := strconv.Atoi(code[0]); err == nil && n >= 100 && n <= 999 {
					status = n
				}
			}
			continue
		}
		headers.Add(textproto.CanonicalMIMEHeaderKey(name), value)
	}
	return status, headers, rest, true
}

func hopByHop(name string) bool {
	switch strings.ToLower(name) {
	case "connection", "keep-alive", "proxy-connection", "transfer-encoding", "upgrade", "trailer", "te":
		return true
	}
	return false
}
