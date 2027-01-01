package httpserver

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestNewServerConfiguresAddressHandlerAndTimeouts(t *testing.T) {
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	server := NewServer("127.0.0.1:8080", handler)

	if server.Addr != "127.0.0.1:8080" || server.Handler == nil {
		t.Fatalf("server = %#v", server)
	}
	if server.ReadHeaderTimeout != 5*time.Second || server.ReadTimeout != 30*time.Second || server.WriteTimeout != 2*time.Minute || server.IdleTimeout != 2*time.Minute {
		t.Fatalf("unexpected server timeouts: %#v", server)
	}
}

func TestShutdownServerDrainsOrClosesActiveRequest(t *testing.T) {
	for _, mode := range []string{"drain", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			entered := make(chan struct{})
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(entered)
				select {
				case <-release:
					w.WriteHeader(http.StatusNoContent)
				case <-r.Context().Done():
				}
			}))
			defer server.Close()

			type response struct {
				status int
				err    error
			}
			result := make(chan response, 1)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				resp, err := server.Client().Do(req)
				if err != nil {
					result <- response{err: err}
					return
				}
				resp.Body.Close()
				result <- response{status: resp.StatusCode}
			}()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("request did not reach the server")
			}

			if mode == "drain" {
				server.Config.RegisterOnShutdown(func() { close(release) })
				if err := shutdownServer(ctx, server.Config); err != nil {
					t.Fatal(err)
				}
				if got := <-result; got.err != nil || got.status != http.StatusNoContent {
					t.Fatalf("drained request: status=%d, error=%v", got.status, got.err)
				}
				return
			}

			expired, expire := context.WithTimeout(context.Background(), 0)
			defer expire()
			if err := shutdownServer(expired, server.Config); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("shutdown error = %v, want deadline exceeded", err)
			}
			if got := <-result; got.err == nil || ctx.Err() != nil {
				t.Fatalf("request should disconnect before client timeout: status=%d, error=%v", got.status, got.err)
			}
		})
	}
}

func TestWithRequestLoggingAndRecoveryLogsSuccessfulRequest(t *testing.T) {
	logs := captureLogs(t, func() {
		handler := WithRequestLoggingAndRecovery(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("ok"))
		}))
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/test%2Fitem?token=private", nil))
	})

	for _, want := range []string{"access method=GET", `path="/test%2Fitem"`, "status=200", "bytes=2"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("logs = %q, want %q", logs, want)
		}
	}
	if strings.Contains(logs, "token=private") {
		t.Fatalf("logs include the query: %q", logs)
	}
}

func TestWithRequestLoggingAndRecoveryLogsExplicitStatus(t *testing.T) {
	logs := captureLogs(t, func() {
		handler := WithRequestLoggingAndRecovery(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
		}))
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/resource", nil))
	})

	if !strings.Contains(logs, "status=201") {
		t.Fatalf("logs = %q, want explicit status", logs)
	}
}

func TestWithRequestLoggingAndRecoveryRecoversInvalidStatusBeforeResponse(t *testing.T) {
	logs := captureLogs(t, func() {
		handler := WithRequestLoggingAndRecovery(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(99)
		}))
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/invalid-status", nil))
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
		}
	})

	if !strings.Contains(logs, "panic method=GET") || !strings.Contains(logs, "status=500") {
		t.Fatalf("logs = %q", logs)
	}
}

func TestWithRequestLoggingAndRecoveryPreservesFinalStatusAfterInformationalHeader(t *testing.T) {
	logs := captureLogs(t, func() {
		writer := &informationalResponseWriter{}
		handler := WithRequestLoggingAndRecovery(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.WriteHeader(http.StatusNoContent)
		}))
		handler.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/test", nil))
	})

	if !strings.Contains(logs, "status=204") {
		t.Fatalf("logs = %q, want final status", logs)
	}
}

func TestWithRequestLoggingAndRecoveryRecoversPanicBeforeResponse(t *testing.T) {
	logs := captureLogs(t, func() {
		handler := WithRequestLoggingAndRecovery(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(&url.Error{Op: "Get", URL: "http://example.test/?token=panic-secret", Err: errors.New("request failed")})
		}))
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/test?token=private", nil))
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
		}
	})

	if !strings.Contains(logs, "panic method=GET") || !strings.Contains(logs, "type=*url.Error") || !strings.Contains(logs, "status=500") {
		t.Fatalf("logs = %q", logs)
	}
	if strings.Contains(logs, "token=private") || strings.Contains(logs, "panic-secret") {
		t.Fatalf("logs include a query from the request or panic: %q", logs)
	}
}

func TestWithRequestLoggingAndRecoveryRepanicsAfterResponseStarts(t *testing.T) {
	handler := WithRequestLoggingAndRecovery(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		panic("boom")
	}))

	defer func() {
		if recovered := recover(); recovered != http.ErrAbortHandler {
			t.Fatalf("panic = %v, want http.ErrAbortHandler", recovered)
		}
	}()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/test", nil))
}

func TestWithRequestLoggingAndRecoveryRepanicsAfterFlush(t *testing.T) {
	for _, method := range []string{"controller", "direct"} {
		t.Run(method, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler := WithRequestLoggingAndRecovery(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if method == "direct" {
					flusher, ok := w.(http.Flusher)
					if !ok {
						t.Fatal("wrapped writer lost Flusher")
					}
					flusher.Flush()
				} else if err := http.NewResponseController(w).Flush(); err != nil {
					t.Fatal(err)
				}
				panic("boom")
			}))

			defer func() {
				if recovered := recover(); recovered != http.ErrAbortHandler {
					t.Errorf("panic = %v, want http.ErrAbortHandler", recovered)
				}
				if !recorder.Flushed || recorder.Code != http.StatusOK || recorder.Body.Len() != 0 {
					t.Errorf("flushed = %v, status = %d, body = %q", recorder.Flushed, recorder.Code, recorder.Body.String())
				}
			}()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
		})
	}
}

func TestWithRequestLoggingAndRecoveryPreservesAbortBeforeWrite(t *testing.T) {
	writer := &informationalResponseWriter{}
	handler := WithRequestLoggingAndRecovery(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))

	defer func() {
		if recovered := recover(); recovered != http.ErrAbortHandler {
			t.Errorf("panic = %v, want http.ErrAbortHandler", recovered)
		}
		if len(writer.statuses) != 0 {
			t.Errorf("status writes during abort = %v, want none", writer.statuses)
		}
	}()
	handler.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/", nil))
}

func TestDrainServerWaitsForServeToObserveShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	synctest.Test(t, func(t *testing.T) {
		server := NewServer(listener.Addr().String(), http.NotFoundHandler())
		start, served := make(chan struct{}), make(chan error, 1)
		drained := make(chan error, 1)
		go func() {
			<-start
			served <- server.Serve(listener)
		}()
		go func() { drained <- drainServer(context.Background(), server, served) }()

		// With Serve still gated, only the join should keep the drain blocked.
		synctest.Wait()
		select {
		case err := <-drained:
			t.Errorf("drain returned before Serve started: %v", err)
		default:
		}
		close(start)
		if !t.Failed() {
			if err := <-drained; err != nil {
				t.Fatal(err)
			}
			if err := listener.Close(); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("listener was not closed by shutdown: %v", err)
			}
		}
	})
}

func TestWithRequestLoggingAndRecoveryAbortsAndClosesHijackedConnection(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()
	if err := clientConn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	handler := WithRequestLoggingAndRecovery(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Fatal(err)
		}
		panic("after hijack")
	}))
	writer := unwrapWriter{&testHijackWriter{ResponseWriter: httptest.NewRecorder(), conn: serverConn}}
	logs := captureLogs(t, func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Errorf("panic = %v, want http.ErrAbortHandler", recovered)
			}
		}()
		handler.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/", nil))
	})
	if !strings.Contains(logs, "status=0") {
		t.Fatalf("hijacked response was logged as committed: %q", logs)
	}
	var b [1]byte
	if n, err := clientConn.Read(b[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("read after hijack panic = (%d, %v), want EOF", n, err)
	}
}

type unwrapWriter struct{ http.ResponseWriter }

func (w unwrapWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type testHijackWriter struct {
	http.ResponseWriter
	conn net.Conn
}

func (w *testHijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}

func TestWithRequestLoggingAndRecoveryPreservesWriterCapabilities(t *testing.T) {
	plain := &informationalResponseWriter{}
	recorder := httptest.NewRecorder()
	for _, test := range []struct {
		writer        http.ResponseWriter
		flush, hijack bool
	}{
		{plain, false, false},
		{recorder, true, false},
		{hijackWriter{plain}, false, true},
		{struct {
			*httptest.ResponseRecorder
			http.Hijacker
		}{recorder, hijackWriter{plain}}, true, true},
	} {
		handler := WithRequestLoggingAndRecovery(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, flush := w.(http.Flusher)
			hijacker, hijack := w.(http.Hijacker)
			if flush != test.flush || hijack != test.hijack {
				t.Fatalf("%T: Flusher=%v, Hijacker=%v; want %v, %v", test.writer, flush, hijack, test.flush, test.hijack)
			}
			if hijack {
				if _, _, err := hijacker.Hijack(); !errors.Is(err, net.ErrClosed) {
					t.Fatalf("Hijack error = %v, want %v", err, net.ErrClosed)
				}
			}
		}))
		handler.ServeHTTP(test.writer, httptest.NewRequest(http.MethodGet, "/", nil))
	}
}

type hijackWriter struct{ http.ResponseWriter }

func (hijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, net.ErrClosed
}

type informationalResponseWriter struct {
	headers  http.Header
	statuses []int
}

func (w *informationalResponseWriter) Header() http.Header {
	if w.headers == nil {
		w.headers = make(http.Header)
	}
	return w.headers
}

func (w *informationalResponseWriter) WriteHeader(status int) {
	w.statuses = append(w.statuses, status)
}

func (w *informationalResponseWriter) Write(data []byte) (int, error) { return len(data), nil }

func captureLogs(t *testing.T, fn func()) string {
	t.Helper()
	var buffer bytes.Buffer
	originalWriter := log.Writer()
	originalFlags := log.Flags()
	log.SetOutput(&buffer)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(originalWriter)
		log.SetFlags(originalFlags)
	})
	fn()
	return buffer.String()
}
