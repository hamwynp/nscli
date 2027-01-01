// nstui is the full-screen view of what the nscli daemon knows.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/hamwynp/nscli/cmd"
	"github.com/hamwynp/nscli/internal/client"
	"github.com/hamwynp/nscli/internal/config"
)

func main() {
	var o client.Options
	version := flag.Bool("version", false, "print the version")
	flag.BoolVar(&o.Demo, "demo", false, "made-up data, no daemon")
	flag.BoolVar(&o.Local, "local", false, "use this machine's daemon, not the connected one")
	flag.Parse()
	if *version {
		fmt.Println("nstui", config.Version)
		return
	}
	if err := cmd.OpenTUI(o); err != nil {
		fmt.Fprintln(os.Stderr, "nstui:", err)
		os.Exit(1)
	}
}
