# nscli / nstui

Network monitoring CLI + full-screen TUI. Track uptime, latency, open ports, and ping limits for any number of hosts. Runs a persistent background daemon so monitoring continues on servers and Raspberry Pis even when the TUI is closed.

## Install

```sh
make install   # builds nscli and nstui → ~/.local/bin/
```

**Cross-compile for Raspberry Pi / ARM server:**

```sh
GOOS=linux GOARCH=arm64 go build -o nstui ./nstui/
scp nstui pi@raspberrypi:~/.local/bin/
```

---

## CLI — `nscli`

### Manage hosts

```sh
nscli monitor add <host>        # start monitoring a host
nscli monitor remove <host>     # stop monitoring (also removes from all groups)
nscli monitor list              # list all monitored hosts
```

### Manage groups

Hosts can belong to multiple groups. Groups appear as tabs in the TUI.

```sh
nscli monitor group add <host> <group>     # add host to a group (creates group if needed)
nscli monitor group remove <host> <group>  # remove host from a group
nscli monitor group list                   # list all groups
nscli monitor group list <group>           # list hosts in a specific group
```

### Daemon

The daemon runs in the background, pinging all hosts every 10 seconds and writing to `~/.nscli/history/<host>.jsonl`. History is kept for 30 days.

```sh
nscli monitor daemon            # start daemon (foreground)
nscli monitor daemon status     # check if daemon is running
nscli monitor daemon install-service   # install systemd user service
```

**Enable daemon on boot (after install-service):**

```sh
systemctl --user enable --now nscli-monitor
```

---

## TUI — `nstui`

Launch the live monitoring dashboard:

```sh
nstui
```

### List view

| Key | Action |
|-----|--------|
| `j` / `↓` | Move down |
| `k` / `↑` | Move up |
| `gg` | Go to top |
| `G` | Go to bottom |
| `Ctrl+d` | Half-page down |
| `Ctrl+u` | Half-page up |
| `Enter` | Open host detail |
| `Tab` | Next group tab |
| `Shift+Tab` | Previous group tab |
| `/` | Search / filter hosts |
| `s` | Cycle sort: name → uptime → latency |
| `v` | Enter visual select mode (j/k extends selection) |
| `Space` | Toggle selection of current host |
| `y` | Yank selected host(s) to a group (prompts for group name) |
| `x` | Remove current host from the active group tab |
| `Esc` | Exit visual mode / clear selection / clear search |
| `r` | Rescan current host |
| `R` | Rescan all hosts |
| `q` | Quit |

**Multi-select workflow:**

1. Press `v` to enter visual mode, move `j`/`k` to select a range — or press `Space` on individual hosts.
2. Press `y` to yank: type a group name and press `Enter`.
3. The hosts are added to that group and it appears as a new tab.

**Removing from a group:** navigate to the group tab and press `x` on a host to remove it from that group (the host stays in "All").

### Detail view

Opened with `Enter` on a host. Shows Overview, Ping Limits, Uptime Graph, and Open Ports sections.

| Key | Action |
|-----|--------|
| `Tab` / `Shift+Tab` | Cycle section focus (cyan border = active) |
| `j` / `k` | Scroll whole view (or scroll ports list when Ports focused) |
| `d` | Cycle uptime period: Hour → Day → Week → Month → Year |
| `r` | Trigger fresh ping + port scan |
| `Esc` / `b` | Back to list |
| `q` | Quit |

**Ports section:** when focused (Tab to it), `j`/`k` scroll through the port list. Shows "↑ N more above / ↓ N more below" indicators.

---

## Data files

All data lives in `~/.nscli/`:

| Path | Contents |
|------|----------|
| `~/.nscli/data.json` | Host list and groups |
| `~/.nscli/history/<host>.jsonl` | Per-host ping history (JSONL, 30-day retention) |
| `~/.nscli/scans/<host>.json` | Last known port scan result (versioned JSON) |
| `~/.nscli/daemon.pid` | Daemon PID file |

**Future-proof format:** scan files use a versioned JSON schema (`"v": 1`). New monitoring types (HTTP checks, TLS expiry, etc.) can be added as new fields without breaking existing data.
