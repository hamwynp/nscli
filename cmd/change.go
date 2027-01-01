package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hamwynp/nscli/internal/client"
	"github.com/hamwynp/nscli/internal/defaults"
)

var (
	addGroup string
	addMine  bool
	addStock bool
)

var addCmd = &cobra.Command{
	Use:   "add <host>...",
	Short: "Watch more sites or servers (- reads them from a file or pipe)",
	Args: func(c *cobra.Command, args []string) error {
		if addStock {
			return cobra.NoArgs(c, args)
		}
		return cobra.MinimumNArgs(1)(c, args)
	},
	RunE: func(_ *cobra.Command, args []string) error {
		if addStock {
			return with(addDefaults)
		}
		if len(args) == 1 && args[0] == "-" {
			args = nil
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
					args = append(args, l)
				}
			}
		}
		return with(func(c *client.Client) error {
			n, err := c.Add(args, addGroup, addMine)
			if err != nil {
				return err
			}
			fmt.Printf("%d added, %d already there\n", n, len(args)-n)
			return nil
		})
	},
}

func addDefaults(c *client.Client) error {
	o, err := c.Overview("hour")
	if err != nil {
		return err
	}
	added, all := 0, 0
	for _, g := range defaults.For(o.Country) {
		n, err := c.Add(g.Hosts, g.Name, false)
		if err != nil {
			return err
		}
		added, all = added+n, all+len(g.Hosts)
	}
	fmt.Printf("%d added, %d already there\n", added, all-added)
	return nil
}

var removeCmd = &cobra.Command{
	Use:     "remove <host>...",
	Aliases: []string{"rm"},
	Short:   "Stop watching, and forget the history",
	Args:    cobra.MinimumNArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return with(func(c *client.Client) error {
			n, err := c.Remove(args...)
			if err != nil {
				return err
			}
			fmt.Printf("%d removed\n", n)
			return nil
		})
	},
}

var mineOff bool

var mineCmd = &cobra.Command{
	Use:   "mine <host>",
	Short: "Mark a server as your own: checked every minute, limits measured daily",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return with(func(c *client.Client) error {
			if mineOff {
				return c.SetMine(args[0], false)
			}
			_, err := c.Add(args, "", true)
			return err
		})
	},
}

var groupCmd = &cobra.Command{Use: "group", Short: "Sort sites into groups"}

func init() {
	addCmd.Flags().StringVarP(&addGroup, "group", "g", "", "put them in this group")
	addCmd.Flags().BoolVar(&addMine, "mine", false, "they are your own servers")
	addCmd.Flags().BoolVar(&addStock, "default", false, "the sites a new daemon starts with")
	mineCmd.Flags().BoolVar(&mineOff, "off", false, "no longer")
	groupCmd.AddCommand(
		&cobra.Command{Use: "add <host> <group>", Short: "Put a site in a group", Args: cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, a []string) error {
				return with(func(c *client.Client) error { _, err := c.Add(a[:1], a[1], false); return err })
			}},
		&cobra.Command{Use: "remove <host> <group>", Aliases: []string{"rm"}, Short: "Take a site out of a group", Args: cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, a []string) error {
				return with(func(c *client.Client) error { return c.Ungroup(a[:1], a[1]) })
			}},
		&cobra.Command{Use: "list", Short: "All groups", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				return with(func(c *client.Client) error {
					list, err := c.Sites()
					if err != nil {
						return err
					}
					n := map[string]int{}
					var names []string
					for _, s := range list {
						for _, g := range s.Groups {
							if n[g] == 0 {
								names = append(names, g)
							}
							n[g]++
						}
					}
					for _, g := range names {
						fmt.Printf("%s (%d)\n", g, n[g])
					}
					return nil
				})
			}})
}
