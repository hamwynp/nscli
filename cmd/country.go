package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/hamwynp/nscli/internal/client"
	"github.com/hamwynp/nscli/internal/model"
	"github.com/hamwynp/nscli/internal/text"
)

var countryCmd = &cobra.Command{
	Use:   "country [section or name]",
	Short: "The whole country: providers, ways out, DNS, clouds, apps",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return with(func(c *client.Client) error {
			v, err := c.Country()
			if err != nil {
				return err
			}
			if len(args) > 0 {
				q := strings.ToLower(args[0])
				for _, g := range v.Groups {
					for _, it := range g.Items {
						if it.ID == q || strings.EqualFold(it.Name, q) {
							return showItem(c, it.ID)
						}
					}
				}
				v.Groups = slices.DeleteFunc(v.Groups, func(g model.ItemGroup) bool {
					return g.ID != q && !strings.Contains(strings.ToLower(g.Name), q)
				})
				if len(v.Groups) == 0 {
					return errors.New("nothing like that is watched")
				}
			}
			return show(v, func(w io.Writer) { printCountry(w, v) })
		})
	},
}

func printCountry(w io.Writer, v model.Country) {
	if len(v.Groups) == 0 {
		fmt.Fprintln(w, "Nothing measured yet.")
	}
	for i, g := range v.Groups {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintln(w, strings.ToUpper(g.Name))
		t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, it := range g.Items {
			value := "–"
			if it.Value > 0 {
				value = text.Amount(it.Value, it.Unit)
			}
			about := it.Detail
			if about == "" {
				about = it.Note
			}
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", it.Name, text.StateWord(it.State), value, about)
		}
		t.Flush()
	}
}

func showItem(c *client.Client, id string) error {
	g, err := c.Item(id, rangeFlag)
	if err != nil {
		return err
	}
	return show(g, func(w io.Writer) {
		it := g.Item
		fmt.Fprintf(w, "%s: %s, %s\n", it.Name, text.StateWord(it.State), text.Amount(it.Value, it.Unit))
		if it.Usual > 0 {
			fmt.Fprintf(w, "usually %s\n", text.Amount(it.Usual, it.Unit))
		}
		if it.Detail != "" {
			fmt.Fprintln(w, it.Detail)
		}
		t := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
		for _, h := range it.Hops {
			fmt.Fprintf(t, "%d\t%s\t%s\t%s\n", h.N, h.IP, h.Name, h.CC)
		}
		for _, x := range g.Series {
			fmt.Fprintf(t, "\n%s\t\n", x.Name)
			for _, p := range x.Points {
				fmt.Fprintf(t, "%s\t%s\n", time.Unix(p.T, 0).Format("2006-01-02 15:04"), text.Amount(p.V, x.Unit))
			}
		}
		t.Flush()
	})
}

var siteFresh, siteKnown bool

var siteCmd = &cobra.Command{
	Use:   "site <host>",
	Short: "Everything that can be found out about a site",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return with(func(c *client.Client) error {
			d, err := c.Site(args[0], rangeFlag)
			if siteKnown && err != nil {
				return err
			}
			if !siteKnown && (err != nil || d.Dossier == nil || siteFresh) {
				// not on the list, or nobody looked yet
				if !asJSON {
					fmt.Fprintln(os.Stderr, "Looking, this takes up to half a minute.")
				}
				ctx, cancel := interruptible(3 * time.Minute)
				defer cancel()
				for err == nil && d.Looking { // opening the site made the daemon start already
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(time.Second):
					}
					if d, err = c.Site(args[0], rangeFlag); err != nil {
						return err
					}
				}
				if d.Dossier == nil || siteFresh && time.Now().Unix()-d.Dossier.At > 120 {
					x, err := c.Look(ctx, args[0])
					if err != nil {
						return err
					}
					d.Dossier, d.Sheets, d.Looking = &x, text.Dossier(x, time.Now().Unix()), false
				}
				if d.Site.Host == "" {
					d.Site.Host = d.Dossier.Host
				}
			}
			return show(d, func(w io.Writer) {
				if d.Site.Status != "" {
					fmt.Fprintf(w, "%s: %s, %s\n", d.Site.Host, d.Site.Status, d.Site.Detail)
				}
				for _, s := range d.Sheets {
					fmt.Fprintf(w, "\n%s\n", strings.ToUpper(s.Title))
					t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
					for _, r := range s.Rows {
						mark := " "
						switch r.State {
						case model.Good:
							mark = "✓"
						case model.Odd:
							mark = "!"
						case model.Bad:
							mark = "✗"
						}
						line := r.Value
						if r.Note != "" {
							line += "  (" + r.Note + ")"
						}
						fmt.Fprintf(t, "%s %s\t%s\n", mark, r.Name, line)
					}
					t.Flush()
				}
			})
		})
	},
}

// ---------- telling about changes ----------

var (
	watchNotify bool
	watchAll    bool
)

var watchCmd = &cobra.Command{
	Use:   "watch",
	Short: "Say so as soon as something important changes",
	Args:  cobra.NoArgs,
	RunE: func(*cobra.Command, []string) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		c, err := client.Open(opts)
		if err != nil {
			return err
		}
		defer c.Close()
		level := model.Important
		if watchAll {
			level = model.Normal
		}
		return watch(ctx, time.Minute, func(after int64) ([]model.Event, int64, error) {
			p, err := c.Events(client.EventQuery{Level: level, After: after})
			return p.Events, p.Last, err
		}, func(e model.Event) {
			fmt.Printf("%s  %s\n", time.Unix(e.At, 0).Format("2006-01-02 15:04"), e.Text)
			if watchNotify {
				notify(ctx, e)
			}
		})
	},
}

// watch asks for what is new every so often. What happened before it started isn't news.
func watch(ctx context.Context, every time.Duration, ask func(after int64) ([]model.Event, int64, error), tell func(model.Event)) error {
	last := int64(-1)
	for {
		list, newest, err := ask(max(last, 0))
		switch {
		case err != nil: // asleep, or the line is down: try again
		case last < 0:
			last = newest
		default:
			for _, e := range slices.Backward(list) {
				tell(e)
			}
			last = max(last, newest)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}

func notify(ctx context.Context, e model.Event) {
	head, body, ok := strings.Cut(e.Text, ": ")
	if !ok {
		head, body = e.Text, ""
	}
	urgency := "normal"
	if e.Kind == "net" && e.To != model.Online {
		urgency = "critical"
	}
	// #nosec: no shell, and -- ends the options
	_ = exec.CommandContext(ctx, "notify-send", "-a", "nscli", "-i", "network-wired", "-u", urgency, "--", head, body).Run()
}

const watchUnit = "nscli-watch"

func watchPath() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "systemd", "user", watchUnit+".service"), err
}

func watchOn() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p, err := watchPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	unit := fmt.Sprintf(`[Unit]
Description=nscli, notifications about the internet
After=graphical-session.target
PartOf=graphical-session.target

[Service]
ExecStart=%q watch --notify
Restart=always
RestartSec=60
MemoryMax=100M

[Install]
WantedBy=graphical-session.target
`, exe)
	if err := os.WriteFile(p, []byte(unit), 0o600); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--quiet", watchUnit}, {"restart", watchUnit}} {
		if err := systemctl(args...); err != nil {
			return err
		}
	}
	return nil
}

func watchOff() error {
	p, err := watchPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := systemctl("disable", "--quiet", "--now", watchUnit); err != nil {
		return err
	}
	if err := os.Remove(p); err != nil {
		return err
	}
	return systemctl("daemon-reload")
}

func init() {
	countryCmd.Flags().StringVar(&rangeFlag, "range", "day", "hour, day, week, month, quarter or year, for one thing's history")
	siteCmd.Flags().StringVar(&rangeFlag, "range", "day", "hour, day, week, month, quarter or year (with --json)")
	siteCmd.Flags().BoolVar(&siteKnown, "known", false, "only what is known by now, without waiting")
	siteCmd.Flags().BoolVar(&siteFresh, "fresh", false, "look again now")
	watchCmd.Flags().BoolVar(&watchNotify, "notify", false, "send desktop notifications too")
	watchCmd.Flags().BoolVar(&watchAll, "all", false, "every change, not only the important ones")
	sub := func(use, short string, f func() error) {
		watchCmd.AddCommand(&cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return f() }})
	}
	sub("on", "Notifications from now on, also after a restart", watchOn)
	sub("off", "No more notifications", watchOff)
	sub("state", "Whether notifications are on", func() error {
		on := exec.Command("systemctl", "--user", "--quiet", "is-active", watchUnit).Run() == nil
		return show(map[string]bool{"on": on}, func(w io.Writer) {
			if on {
				fmt.Fprintln(w, "on")
			} else {
				fmt.Fprintln(w, "off")
			}
		})
	})
}
