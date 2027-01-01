package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/hamwynp/nscli/internal/config"
	"github.com/hamwynp/nscli/internal/db"
	"github.com/hamwynp/nscli/internal/demo"
	"github.com/hamwynp/nscli/internal/engine"
)

// SocketPath is where programs on the same machine reach the daemon.
func SocketPath() (string, error) { return config.Path("nscli.sock") }

// Running says whether a daemon answers on the socket.
func Running() bool {
	p, err := SocketPath()
	if err != nil {
		return false
	}
	c, err := net.DialTimeout("unix", p, time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Embedded is a whole daemon inside another program, for nstui without a daemon and for the demo.
// stop ends it.
func Embedded(demoData bool) (h http.Handler, stop func(), err error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, err
	}
	var path, tmp string
	if demoData {
		cfg = config.Default()
		if tmp, err = os.MkdirTemp("", "nscli-demo"); err != nil {
			return nil, nil, err
		}
		path = filepath.Join(tmp, "demo.db")
	} else if path, err = config.Path("history.db"); err != nil {
		return nil, nil, err
	}
	clean := func() {
		if tmp != "" {
			_ = os.RemoveAll(tmp)
		}
	}
	d, err := db.Open(path)
	if err != nil {
		clean()
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	if demoData {
		err = demo.Fill(d, time.Now().Unix())
	} else {
		err = importLegacy(d)
	}
	if err != nil {
		cancel()
		d.Close()
		clean()
		return nil, nil, err
	}
	e := engine.New(d, cfg)
	if !demoData {
		if err := e.Start(); err != nil {
			cancel()
			d.Close()
			return nil, nil, err
		}
	}
	if demoData {
		close(done)
	} else {
		go func() { e.Run(ctx); close(done) }()
	}
	return New(d, e, cfg, demoData).Handler(), func() {
		cancel()
		<-done
		d.Close()
		clean()
	}, nil
}

func importLegacy(d *db.DB) error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	sites, checks, err := d.ImportLegacy(dir, time.Now().Unix())
	if sites > 0 {
		log.Printf("took over %d sites and %d checks from before version 1", sites, checks)
	}
	return err
}

// Serve is the daemon. It measures, answers on the socket, and serves the panel if one is set up.
func Serve(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if Running() {
		return errors.New("a daemon is already running here")
	}
	sock, err := SocketPath()
	if err != nil {
		return err
	}
	_ = os.Remove(sock) // left over from a crash: nobody answered on it
	unix, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	defer unix.Close()
	if err := os.Chmod(sock, 0o600); err != nil {
		return err
	}
	path, err := config.Path("history.db")
	if err != nil {
		return err
	}
	d, err := db.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := importLegacy(d); err != nil {
		return err
	}
	eng := engine.New(d, cfg)
	if err := eng.Start(); err != nil {
		return err
	}
	s := New(d, eng, cfg, false)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	fail := make(chan error, 2)
	local := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { fail <- local.Serve(unix) }()
	servers := []*http.Server{local}
	switch {
	case cfg.Listen == "":
		log.Println("no panel on the network (set one up with: nscli passwd)")
	case cfg.Password == "":
		log.Println("the panel stays closed until it has a password (nscli passwd)")
	default:
		cert, err := Certificate()
		if err != nil {
			return err
		}
		ln, err := net.Listen("tcp", cfg.Listen)
		if err != nil {
			return fmt.Errorf("the panel: %w", err)
		}
		panel := &http.Server{Handler: s.Guarded(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10,
			ErrorLog:  log.New(quiet{}, "", 0),
			TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}}
		go func() { fail <- panel.ServeTLS(ln, "", "") }()
		servers = append(servers, panel)
		log.Println("panel on https, address", cfg.Listen)
	}
	log.Println("nscli", config.Version, "is measuring, history in", path)
	measured := make(chan struct{})
	go func() { eng.Run(ctx); close(measured) }()

	select {
	case <-ctx.Done():
		err = nil
	case err = <-fail:
	}
	cancel()
	bye, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	for _, h := range servers {
		_ = h.Shutdown(bye)
	}
	select {
	case <-measured:
	case <-bye.Done():
	}
	return err
}

// quiet swallows the noise scanners cause on an open port.
type quiet struct{}

func (quiet) Write(p []byte) (int, error) { return len(p), nil }
