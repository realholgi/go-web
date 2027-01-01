package httpserver

import (
	"bufio"
	"errors"
	"log"
	"net"
	"net/http"
	"runtime/debug"
	"time"
)

// WithRequestLoggingAndRecovery logs requests and returns an internal-server-error response for panics before a response starts.
func WithRequestLoggingAndRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &responseRecorder{ResponseWriter: w}
		path := requestPath(r)

		defer func() {
			recovered := recover()
			abortResponse := recovered == http.ErrAbortHandler || (recovered != nil && (recorder.wroteHeader || recorder.hijacked != nil))
			if recovered != nil && recovered != http.ErrAbortHandler {
				log.Printf("panic method=%s path=%q remote=%q type=%T\n%s", r.Method, path, r.RemoteAddr, recovered, debug.Stack())
				if !abortResponse {
					http.Error(recorder, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				}
			}
			status := recorder.Status()
			if (abortResponse || recorder.hijacked != nil) && !recorder.wroteHeader {
				status = 0
			}
			log.Printf(
				"access method=%s path=%q status=%d bytes=%d duration=%s remote=%q",
				r.Method,
				path,
				status,
				recorder.bytesWritten,
				time.Since(start),
				r.RemoteAddr,
			)
			if abortResponse {
				if recorder.hijacked != nil {
					// net/http no longer owns the connection.
					_ = recorder.hijacked.Close()
				}
				panic(http.ErrAbortHandler)
			}
		}()

		next.ServeHTTP(recorder.withOptionalInterfaces(), r)
	})
}

type responseRecorder struct {
	http.ResponseWriter
	status       int
	bytesWritten int
	wroteHeader  bool
	hijacked     net.Conn
}

func (r *responseRecorder) withOptionalInterfaces() http.ResponseWriter {
	_, flush := r.ResponseWriter.(http.Flusher)
	hijacker := findHijacker(r.ResponseWriter)
	switch {
	case flush && hijacker != nil:
		return struct {
			*responseRecorder
			http.Flusher
			http.Hijacker
		}{r, recorderFlusher{r}, recorderHijacker{r, hijacker}}
	case flush:
		return struct {
			*responseRecorder
			http.Flusher
		}{r, recorderFlusher{r}}
	case hijacker != nil:
		return struct {
			*responseRecorder
			http.Hijacker
		}{r, recorderHijacker{r, hijacker}}
	default:
		return r
	}
}

func findHijacker(w http.ResponseWriter) http.Hijacker {
	for {
		switch writer := w.(type) {
		case http.Hijacker:
			return writer
		case interface{ Unwrap() http.ResponseWriter }:
			w = writer.Unwrap()
		default:
			return nil
		}
	}
}

type recorderFlusher struct{ recorder *responseRecorder }

func (f recorderFlusher) Flush() { _ = f.recorder.FlushError() }

type recorderHijacker struct {
	recorder *responseRecorder
	hijacker http.Hijacker
}

func (h recorderHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := h.hijacker.Hijack()
	if err == nil {
		h.recorder.hijacked = conn
	}
	return conn, rw, err
}

func (r *responseRecorder) WriteHeader(status int) {
	if r.wroteHeader {
		return
	}
	r.ResponseWriter.WriteHeader(status)
	if status >= 100 && status <= 199 && status != http.StatusSwitchingProtocols {
		return
	}
	r.status = status
	r.wroteHeader = true
}

func (r *responseRecorder) Write(data []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	n, err := r.ResponseWriter.Write(data)
	r.bytesWritten += n
	return n, err
}

func (r *responseRecorder) FlushError() error {
	err := http.NewResponseController(r.ResponseWriter).Flush()
	// A supported flush can commit the response even if sending it fails.
	if !errors.Is(err, http.ErrNotSupported) {
		r.wroteHeader = true
	}
	return err
}

func (r *responseRecorder) Status() int {
	if r.status == 0 {
		return http.StatusOK
	}
	return r.status
}

func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func requestPath(r *http.Request) string {
	if r.URL == nil {
		return ""
	}
	return r.URL.EscapedPath()
}
