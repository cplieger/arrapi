package transport_test

import (
	"crypto/tls"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/cplieger/arrapi/v4/internal/transport"
)

// The HTTP/2 frame types, flags and error codes frameServer uses (RFC 9113 6 and 7).
const (
	frameData, frameHeaders, frameReset, frameSettings, frameGoAway = 0x0, 0x1, 0x3, 0x4, 0x7

	flagEndStream, flagEndHeaders = 0x1, 0x4

	codeRefusedStream = 0x7
)

// frameServer speaks HTTP/2 frame by frame, for the answers net/http's server never
// gives on demand. first, once set, ends the next stream in place of an answer.
type frameServer struct {
	srv     *httptest.Server
	first   atomic.Pointer[func(conn io.WriteCloser, stream uint32)]
	conns   atomic.Int32
	streams atomic.Int32
	bodies  atomic.Int32 // requests whose headers left a body open, and DATA frames
}

func newFrameServer(t *testing.T) *frameServer {
	t.Helper()
	s := &frameServer{srv: httptest.NewUnstartedServer(http.NotFoundHandler())}
	s.srv.EnableHTTP2 = true
	s.srv.Config.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){
		"h2": func(_ *http.Server, conn *tls.Conn, _ http.Handler) { s.serve(conn) },
	}
	s.srv.StartTLS()
	t.Cleanup(s.srv.Close)
	return s
}

func (s *frameServer) serve(conn *tls.Conn) {
	defer conn.Close()
	s.conns.Add(1)
	if _, err := io.CopyN(io.Discard, conn, int64(len("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"))); err != nil {
		return
	}
	writeFrame(conn, frameSettings, 0, 0, nil)
	head := make([]byte, 9)
	for {
		if _, err := io.ReadFull(conn, head); err != nil {
			return
		}
		if _, err := io.CopyN(io.Discard, conn, int64(head[0])<<16|int64(head[1])<<8|int64(head[2])); err != nil {
			return
		}
		switch head[3] {
		case frameData:
			s.bodies.Add(1)
		case frameHeaders:
			s.streams.Add(1)
			if head[4]&flagEndStream == 0 {
				s.bodies.Add(1)
			}
			stream := binary.BigEndian.Uint32(head[5:])
			if end := s.first.Swap(nil); end != nil {
				(*end)(conn, stream)
				continue
			}
			const name = "x-application-version"
			block := append([]byte{0x88, 0x00, byte(len(name))}, name...) // :status 200, then a literal header
			block = append(append(block, byte(len(v4))), v4...)
			writeFrame(conn, frameHeaders, flagEndHeaders, stream, block)
			writeFrame(conn, frameData, flagEndStream, stream, []byte(`{"id":7}`))
		}
	}
}

func writeFrame(w io.Writer, kind, flags byte, stream uint32, payload []byte) {
	n := len(payload)
	frame := binary.BigEndian.AppendUint32([]byte{byte(n >> 16), byte(n >> 8), byte(n), kind, flags}, stream)
	_, _ = w.Write(append(frame, payload...))
}

// A peer that refuses a stream has not worked on it (RFC 9113 8.7), so the search goes
// out again; one that drops the connection may have.
func TestGetOnceOverHTTP2(t *testing.T) {
	tests := map[string]struct {
		first   func(conn io.WriteCloser, stream uint32)
		streams int32
		fails   bool
	}{
		"an answer": {streams: 1},
		"a graceful GOAWAY before the stream": {streams: 2, first: func(conn io.WriteCloser, _ uint32) {
			writeFrame(conn, frameGoAway, 0, 0, make([]byte, 8)) // last stream 0, NO_ERROR
		}},
		"a refused stream": {streams: 2, first: func(conn io.WriteCloser, stream uint32) {
			writeFrame(conn, frameReset, 0, stream, []byte{0, 0, 0, codeRefusedStream})
		}},
		"a broken connection": {streams: 1, fails: true, first: func(conn io.WriteCloser, _ uint32) {
			_ = conn.Close()
		}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			s := newFrameServer(t)
			c := newClient(t, s.srv.URL, transport.Config{HTTPClient: s.srv.Client()})
			d := detect(t, c, &fake{}, v4)
			s.streams.Store(0)
			s.conns.Store(0)
			if tc.first != nil {
				s.first.Store(&tc.first)
			}
			var out wireItem
			res := c.GetOnce(t.Context(), d, "/api/v3/release?movieId=7", transport.MaxListBytes, &out)
			if res.Accepted() == tc.fails || (out.ID == 7) == tc.fails {
				t.Errorf("GetOnce = (%+v, verdict %v, err %v), want failure %v", out, res.Verdict, res.Err, tc.fails)
			}
			if s.conns.Load() == 0 {
				t.Error("the search went out on the probe's connection, want a new one")
			}
			if n := s.streams.Load(); n != tc.streams {
				t.Errorf("server saw the search on %d streams, want %d", n, tc.streams)
			}
			if n := s.bodies.Load(); n != 0 {
				t.Errorf("server saw %d signs of a request body, want none", n)
			}
		})
	}
}
