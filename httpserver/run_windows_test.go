package httpserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc"
)

func TestWindowsServiceStopsDuringStartup(t *testing.T) {
	testWindowsServiceStop(t, true)
}

func TestWindowsServiceDrainsDespiteRepeatedStop(t *testing.T) {
	testWindowsServiceStop(t, false)
}

func testWindowsServiceStop(t *testing.T, duringStartup bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	gate, entered := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	server := NewServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-gate:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	}))
	bound := make(chan string, 1)
	server.BaseContext = func(listener net.Listener) context.Context {
		bound <- listener.Addr().String()
		if duringStartup {
			<-gate // Serve has the listener but has not started accepting connections.
		}
		return context.Background()
	}

	requests := make(chan svc.ChangeRequest)
	statuses := make(chan svc.Status, 3)
	stopping := make(chan struct{}, 1)
	server.RegisterOnShutdown(func() { stopping <- struct{}{} })
	defer func() {
		release()
		close(requests)
		_ = server.Close()
	}()

	type exit struct {
		specific bool
		code     uint32
	}
	done := make(chan exit, 1)
	go func() {
		specific, code := (&service{server: server}).Execute(nil, requests, statuses)
		close(statuses)
		done <- exit{specific, code}
	}()
	if got := awaitServiceTest(t, ctx, statuses, "Running"); got.State != svc.Running {
		t.Fatalf("first service state = %v, want Running", got.State)
	}
	addr := awaitServiceTest(t, ctx, bound, "listener address")

	client := make(chan error, 1)
	if !duringStartup {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr, nil)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode != http.StatusNoContent {
					err = fmt.Errorf("drained request status = %d, want 204", resp.StatusCode)
				}
			}
			client <- err
		}()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("request did not reach the handler")
		}
	}

	sendStop := func() {
		t.Helper()
		select {
		case requests <- svc.ChangeRequest{Cmd: svc.Stop}:
		case <-ctx.Done():
			t.Fatal("service did not accept Stop")
		}
	}
	sendStop()
	if got := awaitServiceTest(t, ctx, statuses, "StopPending"); got.State != svc.StopPending {
		t.Fatalf("service state = %v, want StopPending", got.State)
	}
	awaitServiceTest(t, ctx, stopping, "HTTP shutdown")
	if !duringStartup {
		// An unbuffered send proves the service accepts the retry during the drain.
		sendStop()
	}
	select {
	case got := <-done:
		t.Fatalf("service exited before release: %+v", got)
	default:
	}
	release()
	if got := awaitServiceTest(t, ctx, done, "service exit"); got != (exit{}) {
		t.Fatalf("service exit = %+v, want success", got)
	}
	for got := range statuses {
		t.Errorf("unexpected extra service status: %+v", got)
	}
	if !duringStartup {
		if err := awaitServiceTest(t, ctx, client, "drained response"); err != nil {
			t.Fatal(err)
		}
	}
}

func awaitServiceTest[T any](t *testing.T, ctx context.Context, ch <-chan T, what string) T {
	t.Helper()
	select {
	case got, ok := <-ch:
		if !ok {
			t.Fatalf("service exited before reporting %s", what)
		}
		return got
	case <-ctx.Done():
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

func TestWindowsServiceRejectsBusyPortBeforeRunning(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	s := &service{server: NewServer(listener.Addr().String(), nil)}
	requests := make(chan svc.ChangeRequest)
	close(requests)
	statuses := make(chan svc.Status, 2)
	specific, code := s.Execute(nil, requests, statuses)
	close(statuses)
	for status := range statuses {
		if status.State == svc.Running {
			t.Fatal("service reported Running with a busy port")
		}
	}
	if !specific || code == 0 {
		t.Fatalf("busy port: expected a service-specific failure, got %v, %d", specific, code)
	}
}
