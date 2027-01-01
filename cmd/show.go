package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/hamwynp/nscli/internal/client"
	"github.com/hamwynp/nscli/internal/model"
	"github.com/hamwynp/nscli/internal/text"
)

var rangeFlag string

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "How the internet is right now",
	Args:  cobra.NoArgs,
	RunE: func(*cobra.Command, []string) error {
		return with(func(c *client.Client) error {
			o, err := c.Overview(rangeFlag)
			if err != nil {
				return err
			}
			return show(o, func(w io.Writer) { printStatus(w, o) })
		})
	},
}

func printStatus(w io.Writer, o model.Overview) {
	if o.Pulse.At == 0 {
		fmt.Fprintln(w, "Nothing measured yet.")
		return
	}
	fmt.Fprintf(w, "%s  for %s\n", text.State(o.Pulse.State), text.Span(o.Now-o.Since))
	fmt.Fprintf(w, "%s  %s\n\n", o.Country, o.Operator)
	t := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	fmt.Fprintf(t, "Inside\t%d of %d answer\t%s\n", o.Pulse.DomOK, o.Pulse.DomN, text.Ms(o.Pulse.DomRTT))
	fmt.Fprintf(t, "Abroad\t%d of %d answer\t%s\n", o.Pulse.IntlOK, o.Pulse.IntlN, text.Ms(o.Pulse.IntlRTT))
	for _, kind := range []string{"domestic", "international", "upload"} {
		if s, ok := text.LastSpeed(o.Speeds, kind); ok {
			fmt.Fprintf(t, "%s\t%.1f Mbit/s\t%s ago\n", text.SpeedName(kind), s.Mbps, text.Span(o.Now-s.At))
		}
	}
	for _, scope := range []string{"domestic", "international"} {
		var parts []string
		for _, st := range model.Statuses {
			if n := o.Counts[scope][st]; n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", n, st))
			}
		}
		if len(parts) > 0 {
			fmt.Fprintf(t, "Sites, %s\t%s\n", scope, strings.Join(parts, ", "))
		}
	}
	var bad []string
	for _, p := range o.Protos {
		if !p.OK {
			bad = append(bad, p.Name)
		}
	}
	if len(bad) > 0 {
		fmt.Fprintf(t, "Blocked\t%s\n", strings.Join(bad, ", "))
	}
	if o.Used > 0 {
		fmt.Fprintf(t, "Data used\t%s in %s\n", text.Bytes(o.Used), text.Span(o.Now-o.Started))
	}
	t.Flush()
}

var (
	siteGroup, siteStatus string
)

var sitesCmd = &cobra.Command{
	Use:   "sites [search]",
	Short: "All sites and whether they open",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return with(func(c *client.Client) error {
			list, err := c.Sites()
			if err != nil {
				return err
			}
			list = slices.DeleteFunc(list, func(s model.Site) bool {
				return siteGroup != "" && !slices.Contains(s.Groups, siteGroup) || siteStatus != "" && s.Status != siteStatus ||
					len(args) > 0 && !strings.Contains(s.Host, strings.ToLower(args[0]))
			})
			return show(list, func(w io.Writer) {
				t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				for _, s := range list {
					st := s.Status
					if st == "" {
						st = "waiting"
					}
					fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\n", s.Host, st, text.Percent(s.Uptime), text.Ms(s.RTT), s.Detail)
				}
				t.Flush()
			})
		})
	},
}

var (
	eventCount int
	eventKind  string
	eventSite  string
	eventThing string
	eventFull  bool
	eventAll   bool
	eventTop   bool
)

// Small changes, like a site's new web server, are only shown when asked for.
func eventLevel() int {
	switch {
	case eventTop:
		return model.Important
	case eventAll || eventSite != "" || eventThing != "" || eventKind == "about":
		return model.Minor
	}
	return model.Normal
}

var eventsCmd = &cobra.Command{
	Use:   "events [search]",
	Short: "What changed, newest first",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return with(func(c *client.Client) error {
			p, err := c.Events(client.EventQuery{Kind: eventKind, Site: eventSite, Item: eventThing, Q: strings.Join(args, ""), Level: eventLevel()})
			if err != nil {
				return err
			}
			list := p.Events[:min(len(p.Events), eventCount)]
			return show(list, func(w io.Writer) {
				for _, e := range list {
					fmt.Fprintf(w, "%s  %s\n", time.Unix(e.At, 0).Format("2006-01-02 15:04"), e.Text)
					printParts(w, e)
				}
			})
		})
	},
}

// printParts says what the sites of a joined event have in common, and with --full each of them.
func printParts(w io.Writer, e model.Event) {
	for _, l := range []string{text.Counts(e.Networks, 3), text.Counts(e.Reasons, 3)} {
		if l != "" {
			fmt.Fprintln(w, "    "+l)
		}
	}
	if !eventFull {
		return
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, p := range e.Parts {
		fmt.Fprintf(t, "      %s\t%s\t%s\t%s\tnow %s\n", time.Unix(p.At, 0).Format("15:04"), p.Name, p.Detail, p.Owner, p.Now)
	}
	t.Flush()
}

func interruptible(d time.Duration) (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	ctx, cancel := context.WithTimeout(ctx, d)
	return ctx, func() { cancel(); stop() }
}

var checkCmd = &cobra.Command{
	Use:   "check <site>",
	Short: "Open a site now and show where it stops",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return with(func(c *client.Client) error {
			ctx, cancel := interruptible(2 * time.Minute)
			defer cancel()
			r, err := c.Check(ctx, args[0])
			if err != nil {
				return err
			}
			return show(r, func(w io.Writer) {
				fmt.Fprintf(w, "%s: %s, %s\n\n", r.Host, r.Status, r.Detail)
				t := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
				for _, s := range r.Steps {
					fmt.Fprintf(t, "%s %s\t%s\t%s\n", text.Mark(s.OK), s.Name, text.Ms(s.Ms), s.Detail)
				}
				t.Flush()
			})
		})
	},
}

var limitsCmd = &cobra.Command{
	Use:   "limits <server or domain>",
	Short: "Find out what a server and its domain can do",
	Long: `Find out what a server and its domain can do: packet size, ping pace, open ports,
certificate, domain registration, web server.

On one of your own (nscli mine <host>) it also raises the load step by step: requests
per second (up to 80), connections at once (up to 256), header and upload sizes.`,
	Args: cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return with(func(c *client.Client) error {
			ctx, cancel := interruptible(6 * time.Minute)
			defer cancel()
			if !asJSON {
				fmt.Fprintln(os.Stderr, "Measuring, this takes up to two minutes.")
			}
			l, err := c.Limits(ctx, args[0])
			if err != nil {
				return err
			}
			return show(l, func(w io.Writer) {
				t := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
				for _, g := range text.Limits(l, time.Now().Unix()) {
					fmt.Fprintf(t, "\n%s\t\n", strings.ToUpper(g.Title))
					for _, r := range g.Rows {
						fmt.Fprintf(t, "%s\t%s\n", r[0], r[1])
					}
				}
				t.Flush()
			})
		})
	},
}

func init() {
	statusCmd.Flags().StringVar(&rangeFlag, "range", "day", "hour, day, week, month, quarter or year (with --json)")
	sitesCmd.Flags().StringVarP(&siteGroup, "group", "g", "", "only this group")
	sitesCmd.Flags().StringVarP(&siteStatus, "status", "s", "", "only open, filtered, refused or unreachable ones")
	eventsCmd.Flags().IntVarP(&eventCount, "number", "n", 30, "how many")
	eventsCmd.Flags().StringVarP(&eventKind, "kind", "k", "", "only net, country, site, about, proto, address, limits or monitor")
	eventsCmd.Flags().BoolVar(&eventFull, "full", false, "list every site of changes that happened together")
	eventsCmd.Flags().StringVar(&eventThing, "thing", "", "only about one thing of the country, by its id in --json country")
	eventsCmd.Flags().BoolVar(&eventTop, "important", false, "only what the whole country notices")
	eventsCmd.Flags().BoolVar(&eventAll, "all", false, "small changes too")
	eventsCmd.Flags().StringVar(&eventSite, "site", "", "only this site")
}
