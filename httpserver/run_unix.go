//go:build unix

package httpserver

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

// Run starts an HTTP server that drains active requests on SIGINT or SIGTERM.
func Run(addr string, handler http.Handler, _ string) {
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	server := NewServer(addr, handler)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Listening on http://%s", listener.Addr())
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()

	select {
	case err := <-done:
		log.Fatal(err)
	case <-signals.Done():
		stop()
	}

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := shutdownServer(ctx, server); err != nil {
		log.Fatalf("forced server shutdown: %v", err)
	}
}
