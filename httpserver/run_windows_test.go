package httpserver

import (
	"net"
	"testing"

	"golang.org/x/sys/windows/svc"
)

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
