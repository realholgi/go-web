//go:build windows

package httpserver

import (
	"context"
	"log"
	"net"
	"net/http"

	"golang.org/x/sys/windows/svc"
)

type service struct {
	server *http.Server
}

func (s *service) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	listener, err := net.Listen("tcp", s.server.Addr)
	if err != nil {
		log.Printf("server: %v", err)
		return true, 1
	}
	defer listener.Close()

	serveErr := make(chan error, 1)
	go func() { serveErr <- s.server.Serve(listener) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-serveErr:
			if err != http.ErrServerClosed {
				log.Printf("server: %v", err)
				return true, 1
			}
			return false, 0
		case request, ok := <-requests:
			if !ok {
				return false, 0
			}
			switch request.Cmd {
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
				defer cancel()
				if err := shutdownServer(ctx, s.server); err != nil {
					log.Printf("forced server shutdown: %v", err)
					return true, 1
				}
				return false, 0
			}
		}
	}
}

// Run starts an HTTP server directly or through the Windows service manager.
func Run(addr string, handler http.Handler, serviceName string) {
	server := NewServer(addr, handler)
	isService, err := svc.IsWindowsService()
	if err != nil {
		log.Fatalf("service detection: %v", err)
	}
	if isService {
		if err := svc.Run(serviceName, &service{server: server}); err != nil {
			log.Fatalf("service: %v", err)
		}
		return
	}
	log.Printf("Listening on http://%s", addr)
	log.Fatal(server.ListenAndServe())
}
