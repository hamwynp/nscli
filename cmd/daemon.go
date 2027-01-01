package cmd

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/hamwynp/nscli/internal/client"
	"github.com/hamwynp/nscli/internal/config"
	"github.com/hamwynp/nscli/internal/db"
	"github.com/hamwynp/nscli/internal/server"
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "The daemon: measure, keep the history, serve the panel",
	Args:  cobra.NoArgs,
	RunE: func(*cobra.Command, []string) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return server.Serve(ctx)
	},
}

// bridge is the far end of an ssh connection: it joins ssh's input and output to the daemon's socket.
var bridgeCmd = &cobra.Command{
	Use: "bridge", Short: "Used over SSH by other machines", Hidden: true, Args: cobra.NoArgs,
	RunE: func(*cobra.Command, []string) error {
		p, err := server.SocketPath()
		if err != nil {
			return err
		}
		c, err := net.DialTimeout("unix", p, 5*time.Second)
		if err != nil {
			return errors.New("the daemon isn't running there")
		}
		defer c.Close()
		go func() {
			_, _ = io.Copy(c, os.Stdin)
			c.Close()
		}()
		_, _ = io.Copy(os.Stdout, c)
		return nil
	},
}

var passwdCmd = &cobra.Command{
	Use:   "passwd",
	Short: "Set the web panel's password on this machine, and switch the panel on",
	Args:  cobra.NoArgs,
	RunE: func(*cobra.Command, []string) error {
		pass, err := askPassword()
		if err != nil {
			return err
		}
		if len([]rune(pass)) < 10 {
			return errors.New("use 10 characters or more")
		}
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if cfg.Password, err = server.HashPassword(pass); err != nil {
			return err
		}
		if cfg.Listen == "" {
			cfg.Listen = ":5151"
		}
		if err := cfg.Save(); err != nil {
			return err
		}
		// whoever was signed in with the old one has to sign in again
		if p, err := config.Path("history.db"); err == nil {
			if _, err := os.Stat(p); err == nil {
				if d, err := db.Open(p); err == nil {
					_ = d.DropSessions()
					d.Close()
				}
			}
		}
		fmt.Println("Saved. Restart the daemon to use it: nscli service restart")
		return nil
	},
}

func askPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
		return strings.TrimRight(string(data), "\r\n"), err
	}
	ask := func(q string) (string, error) {
		fmt.Fprint(os.Stderr, q)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	a, err := ask("New password: ")
	if err != nil {
		return "", err
	}
	b, err := ask("Again: ")
	if err == nil && a != b {
		err = errors.New("those were different")
	}
	return a, err
}

var connectBin string

var connectCmd = &cobra.Command{
	Use:   "connect <ssh name>",
	Short: "Use the daemon on another machine, over SSH (- goes back to this one)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if len(args) == 0 {
			if cfg.Remote == "" {
				fmt.Println("this computer")
			} else {
				fmt.Println(cfg.Remote)
			}
			return nil
		}
		cfg.Remote, cfg.RemoteBin = args[0], connectBin
		if args[0] == "-" {
			cfg.Remote, cfg.RemoteBin = "", ""
			return cfg.Save()
		}
		if strings.HasPrefix(args[0], "-") {
			return errors.New("that isn't an ssh name")
		}
		c := client.Remote(cfg.Remote, cfg.RemoteBin)
		defer c.Close()
		o, err := c.Overview("day")
		if err != nil {
			return err
		}
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Printf("connected to %s (nscli %s)\n", cfg.Remote, o.Version)
		return nil
	},
}

var (
	panelPrint bool
	panelIdle  time.Duration
)

// The panel's door on this computer: the page through the daemon's connection, so no password is
// needed. A random key in the address keeps other programs and websites out.
var panelCmd = &cobra.Command{
	Use:   "panel",
	Short: "Open the web panel in the browser",
	Args:  cobra.NoArgs,
	RunE: func(*cobra.Command, []string) error {
		c, err := client.Open(opts)
		if err != nil {
			return err
		}
		defer c.Close()
		raw := make([]byte, 24)
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		key := hex.EncodeToString(raw)
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
		here := ln.Addr().String()
		link := "http://" + here + "/?key=" + key
		fmt.Println(link)
		if !panelPrint {
			if err := browse(link); err != nil {
				fmt.Fprintln(os.Stderr, "open that address in a browser")
			}
		}
		fmt.Fprintln(os.Stderr, "Ctrl+C closes it.")
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		h := door(here, key, c.Transport())
		if panelIdle > 0 {
			bored := time.AfterFunc(panelIdle, stop)
			inner := h
			h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				bored.Reset(panelIdle)
				inner.ServeHTTP(w, r)
			})
		}
		srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
		go func() { <-ctx.Done(); srv.Close() }()
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	},
}

func door(here, key string, tr http.RoundTripper) http.Handler {
	to := &url.URL{Scheme: "http", Host: "nscli"}
	proxy := &httputil.ReverseProxy{Transport: tr, Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(to)
		r.Out.Header.Del("Cookie")
	}, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprintf(w, `{"error":%q}`, err.Error())
	}}
	// a name of its own per port, so two panels at once don't sign each other out
	cookie := "nscli-" + here[strings.LastIndex(here, ":")+1:]
	same := func(a string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(key)) == 1 }
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != here { // another name for this address: a website trying to get in
			http.Error(w, "wrong address", http.StatusForbidden)
			return
		}
		if k := r.URL.Query().Get("key"); k != "" && same(k) {
			http.SetCookie(w, &http.Cookie{Name: cookie, Value: key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			q := r.URL.Query()
			q.Del("key")
			http.Redirect(w, r, "/?"+q.Encode(), http.StatusSeeOther)
			return
		}
		if ck, err := r.Cookie(cookie); err != nil || !same(ck.Value) {
			http.Error(w, "open it with: nscli panel", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

func browse(link string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", link).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Start()
	}
	return exec.Command("xdg-open", link).Start()
}

// ---------- systemd ----------

const unitName = "nscli"

var serviceCmd = &cobra.Command{Use: "service", Short: "Run the daemon at boot (systemd, for your user)"}

func unitPath() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "systemd", "user", unitName+".service"), err
}

func systemctl(args ...string) error {
	c := exec.Command("systemctl", append([]string{"--user"}, args...)...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c.Run()
}

func installService() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p, err := unitPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	// NoNewPrivileges would take away ping's right to send, so it isn't set
	unit := fmt.Sprintf(`[Unit]
Description=nscli, watches the internet and keeps the history
StartLimitIntervalSec=0

[Service]
ExecStart=%q serve
Restart=always
RestartSec=15
Nice=5
MemoryMax=600M
TasksMax=300

[Install]
WantedBy=default.target
`, exe)
	if err := os.WriteFile(p, []byte(unit), 0o600); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	if err := systemctl("enable", unitName); err != nil {
		return err
	}
	if err := systemctl("restart", unitName); err != nil {
		return err
	}
	fmt.Println("running, and it starts at boot")
	out, _ := exec.Command("loginctl", "show-user", fmt.Sprint(os.Getuid()), "-p", "Linger", "--value").Output()
	if strings.TrimSpace(string(out)) == "no" {
		fmt.Println("to keep it running while nobody is logged in: sudo loginctl enable-linger $USER")
	}
	return nil
}

func init() {
	connectCmd.Flags().StringVar(&connectBin, "bin", "", "where nscli is over there (default "+client.DefaultRemoteBin+")")
	panelCmd.Flags().BoolVar(&panelPrint, "print", false, "only print the address")
	panelCmd.Flags().DurationVar(&panelIdle, "idle", 0, "close it after this long without a visit, like 2h")
	sub := func(use, short string, f func() error) {
		serviceCmd.AddCommand(&cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return f() }})
	}
	sub("install", "Install or update it, and start it", installService)
	sub("restart", "Start it again", func() error { return systemctl("restart", unitName) })
	sub("status", "How it is doing", func() error { return systemctl("status", "--no-pager", unitName) })
	sub("remove", "Stop and remove it (the history stays)", func() error {
		p, err := unitPath()
		if err != nil {
			return err
		}
		if err := systemctl("disable", "--now", unitName); err != nil {
			return err
		}
		if err := os.Remove(p); err != nil {
			return err
		}
		return systemctl("daemon-reload")
	})
}
