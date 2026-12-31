package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
)

func openDaemonListener(addr string, httpsEnabled bool) (net.Listener, error) {
	ln, err := inheritedDaemonListener()
	if err != nil {
		return nil, err
	}
	if ln == nil {
		ln, err = net.Listen("tcp", addr)
		if err != nil {
			return nil, err
		}
	}
	// The socket's real bind address controls the TLS requirement, whether
	// this process or the service manager bound it.
	if !httpsEnabled && !ln.Addr().(*net.TCPAddr).IP.IsLoopback() {
		_ = ln.Close()
		return nil, errors.New("refusing non-loopback HTTP listener without TLS")
	}
	return ln, nil
}

func serveDaemonHTTP(ctx context.Context, srv *http.Server, ln net.Listener, readyURL string) error {
	if ctx.Err() != nil {
		return nil
	}
	if err := bundle.NotifyReady(); err != nil {
		return fmt.Errorf("systemd readiness notification failed: %w", err)
	}
	fmt.Printf("READY %s\n", readyURL)
	_ = os.Stdout.Sync()

	servingDone := make(chan struct{})
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		select {
		case <-servingDone:
			return
		case <-ctx.Done():
		}
		if err := bundle.NotifyStopping(); err != nil {
			log.Printf("systemd stopping notification failed: %v", err)
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			_ = srv.Close()
		}
	}()
	err := srv.Serve(ln)
	close(servingDone)
	<-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
