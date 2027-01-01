// Package client talks to a daemon: on this machine, on another one over SSH, or inside this program.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/hamwynp/nscli/internal/config"
	"github.com/hamwynp/nscli/internal/model"
	"github.com/hamwynp/nscli/internal/server"
)

type Client struct {
	http *http.Client
	// Where says what it talks to: "home-server", "this computer" or "demo".
	Where string
	stop  func()
}

// Options choose the daemon. By default it is the one `nscli connect` named, then the one on this
// machine.
type Options struct {
	Demo  bool
	Local bool // ignore the remote one
	Embed bool // without a daemon, measure inside this program
}

// ErrNoDaemon says what to do about it.
var ErrNoDaemon = errors.New(`no daemon is running here
  start one:             nscli service install
  or use another one's:  nscli connect <ssh name>`)

func Open(o Options) (*Client, error) {
	if o.Demo {
		return embedded(true, "demo")
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	if cfg.Remote != "" && !o.Local {
		return Remote(cfg.Remote, cfg.RemoteBin), nil
	}
	if server.Running() {
		sock, err := server.SocketPath()
		if err != nil {
			return nil, err
		}
		tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}}
		return &Client{http: &http.Client{Transport: tr}, Where: "this computer", stop: tr.CloseIdleConnections}, nil
	}
	if o.Embed {
		return embedded(false, "this computer, while open")
	}
	return nil, ErrNoDaemon
}

// Remote reaches the daemon on an ssh host. SSH is the lock and the key: nothing else is exposed.
func Remote(host, bin string) *Client {
	if bin == "" {
		bin = DefaultRemoteBin
	}
	tr := &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) { return dialSSH(host, bin) },
		// every connection is an ssh process of its own
		MaxConnsPerHost: 3, MaxIdleConnsPerHost: 2, IdleConnTimeout: 5 * time.Minute,
	}
	return &Client{http: &http.Client{Transport: tr}, Where: host, stop: tr.CloseIdleConnections}
}

// DefaultRemoteBin is where the deploy script puts it. The shell over there fills in the ~.
const DefaultRemoteBin = "~/.local/bin/nscli"

func embedded(demo bool, where string) (*Client, error) {
	h, stop, err := server.Embedded(demo)
	if err != nil {
		return nil, err
	}
	return &Client{http: &http.Client{Transport: direct{h}}, Where: where, stop: stop}, nil
}

func (c *Client) Close() {
	if c.stop != nil {
		c.stop()
	}
}

// Transport lets the panel's local door pass requests on.
func (c *Client) Transport() http.RoundTripper { return c.http.Transport }

// ---------- a connection through ssh ----------

type sshConn struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  io.ReadCloser
	errs *tail
	once sync.Once
}

func dialSSH(host, bin string) (net.Conn, error) {
	// #nosec: both come from the user's own config file
	cmd := exec.Command("ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=12", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3", "--", host, bin+" bridge")
	errs := &tail{}
	cmd.Stderr = errs
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &sshConn{cmd: cmd, in: in, out: out, errs: errs}, nil
}

func (c *sshConn) Read(p []byte) (int, error) {
	n, err := c.out.Read(p)
	if err != nil && n == 0 {
		_ = c.Close()
		if s := c.errs.last(); s != "" {
			return 0, errors.New(s)
		}
	}
	return n, err
}

func (c *sshConn) Write(p []byte) (int, error) { return c.in.Write(p) }

func (c *sshConn) Close() error {
	c.once.Do(func() {
		_ = c.in.Close()
		t := time.AfterFunc(2*time.Second, func() { _ = c.cmd.Process.Kill() })
		_ = c.cmd.Wait()
		t.Stop()
	})
	return nil
}

type sshAddr string

func (sshAddr) Network() string  { return "ssh" }
func (a sshAddr) String() string { return string(a) }

func (c *sshConn) LocalAddr() net.Addr              { return sshAddr("here") }
func (c *sshConn) RemoteAddr() net.Addr             { return sshAddr("there") }
func (c *sshConn) SetDeadline(time.Time) error      { return nil }
func (c *sshConn) SetReadDeadline(time.Time) error  { return nil }
func (c *sshConn) SetWriteDeadline(time.Time) error { return nil }

// tail keeps ssh's last words.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 2000 {
		t.b = t.b[len(t.b)-2000:]
	}
	return len(p), nil
}

func (t *tail) last() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(t.b)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// ---------- a daemon in the same program ----------

type direct struct{ h http.Handler }

func (d direct) RoundTrip(r *http.Request) (*http.Response, error) {
	w := &recorder{head: http.Header{}, code: 200}
	if r.Body == nil {
		r.Body = http.NoBody
	}
	d.h.ServeHTTP(w, r)
	return &http.Response{StatusCode: w.code, Status: fmt.Sprint(w.code, " ", http.StatusText(w.code)), Header: w.head, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Body: io.NopCloser(&w.body), ContentLength: int64(w.body.Len()), Request: r}, nil
}

type recorder struct {
	head http.Header
	body bytes.Buffer
	code int
}

func (r *recorder) Header() http.Header         { return r.head }
func (r *recorder) Write(p []byte) (int, error) { return r.body.Write(p) }
func (r *recorder) WriteHeader(code int)        { r.code = code }

// ---------- the API ----------

func (c *Client) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://nscli/api/"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("%s: %w", c.Where, err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var e struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(res.Body).Decode(&e) != nil || e.Error == "" {
			e.Error = res.Status
		}
		return errors.New(e.Error)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (c *Client) get(path string, q url.Values, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	return c.call(ctx, http.MethodGet, path+"?"+q.Encode(), nil, out)
}

func (c *Client) post(ctx context.Context, path string, in server.Request, out any) error {
	return c.call(ctx, http.MethodPost, path, in, out)
}

func (c *Client) Overview(rng string) (o model.Overview, err error) {
	err = c.get("overview", url.Values{"range": {rng}}, &o)
	return o, err
}

func (c *Client) Sites() (l []model.Site, err error) {
	err = c.get("sites", nil, &l)
	return l, err
}

func (c *Client) Site(host, rng string) (d model.SiteDetail, err error) {
	err = c.get("site", url.Values{"host": {host}, "range": {rng}}, &d)
	return d, err
}

func (c *Client) Country() (v model.Country, err error) {
	err = c.get("country", nil, &v)
	return v, err
}

func (c *Client) Item(id, rng string) (v model.Signal, err error) {
	err = c.get("item", url.Values{"id": {id}, "range": {rng}}, &v)
	return v, err
}

// EventQuery picks events. Empty fields don't limit anything.
type EventQuery struct {
	Kind, Site, Item, Q string
	Level               int
	Before, After       int64
}

func (c *Client) Events(q EventQuery) (p server.EventPage, err error) {
	err = c.get("events", url.Values{"kind": {q.Kind}, "site": {q.Site}, "item": {q.Item}, "q": {q.Q}, "level": {fmt.Sprint(q.Level)},
		"before": {fmt.Sprint(q.Before)}, "after": {fmt.Sprint(q.After)}}, &p)
	return p, err
}

func (c *Client) change(path string, q server.Request) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out := map[string]any{}
	err := c.post(ctx, path, q, &out)
	return out, err
}

func count(m map[string]any, key string) int { n, _ := m[key].(float64); return int(n) }

// Add returns how many of the hosts were new.
func (c *Client) Add(hosts []string, group string, mine bool) (int, error) {
	m, err := c.change("add", server.Request{Hosts: hosts, Group: group, Mine: mine})
	return count(m, "added"), err
}

func (c *Client) Remove(hosts ...string) (int, error) {
	m, err := c.change("remove", server.Request{Hosts: hosts})
	return count(m, "removed"), err
}

func (c *Client) Ungroup(hosts []string, group string) error {
	_, err := c.change("ungroup", server.Request{Hosts: hosts, Group: group})
	return err
}

func (c *Client) SetMine(host string, mine bool) error {
	_, err := c.change("mine", server.Request{Hosts: []string{host}, Mine: mine})
	return err
}

func (c *Client) Check(ctx context.Context, host string) (r model.Report, err error) {
	err = c.post(ctx, "check", server.Request{Hosts: []string{host}}, &r)
	return r, err
}

// Look finds out everything about a site now.
func (c *Client) Look(ctx context.Context, host string) (d model.Dossier, err error) {
	err = c.post(ctx, "look", server.Request{Hosts: []string{host}}, &d)
	return d, err
}

func (c *Client) Limits(ctx context.Context, host string) (l model.Limits, err error) {
	err = c.post(ctx, "limits", server.Request{Hosts: []string{host}}, &l)
	return l, err
}
