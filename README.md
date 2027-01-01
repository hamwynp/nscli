<div align="center">

# nscli

**Keeps an eye on a country's internet, and on your own servers.**

A small daemon measures around the clock and keeps the history. Look at it in the terminal (`nstui`),
from scripts (`nscli`), or in a web panel.

[![build](https://github.com/hamwynp/nscli/actions/workflows/release.yml/badge.svg)](https://github.com/hamwynp/nscli/actions/workflows/release.yml)
[![license: MIT](https://img.shields.io/badge/license-MIT-a2cffe.svg)](LICENSE)
![platforms](https://img.shields.io/badge/platforms-Linux%20%C2%B7%20macOS%20%C2%B7%20Windows-8bd5ca.svg)

![nstui, the network page](docs/screenshots/tui-network.png)

</div>

## Why

"The internet is down" can mean many things: one site is filtered, a protocol stopped working,
everything abroad is cut while sites at home still load, or the router lost its line. nscli tells
these apart, writes down when each of them began and ended, and runs on a server at home, so the
history has no holes when your laptop sleeps or sits behind a VPN.

## Features

- **The connection**: reference servers abroad and at home every 30 seconds. Online, limited,
  national network only, or offline, with every interruption and how long it lasted.
- **What gets through**: honest DNS, DNS abroad, DNS over HTTPS and TLS, HTTP/3, SSH, mail, calls
  (STUN), notifications, NTP, ping and IPv6, straight connections to Telegram, WhatsApp, Signal and
  Tor, each with its own history.
- **The whole country**: how much of it the world can reach, every large provider, the carriers that
  take its traffic abroad and their shares, the routes out router by router, the distance to 17
  places, 25 clouds and services, messaging apps as volunteers see them, what 14 DNS servers answer,
  root servers and ports. Each is compared with its own usual value, so what is odd stands out.
- **Colour for what is new**: what has been blocked all along is grey, and a change keeps its colour
  for a week.
- **Everything about a site**: who hosts it and where, its registration, certificates, DNS records,
  what each DNS server says about it, redirects, timings, headers, protection, the sites it loads
  parts from, the way there, other names of the domain, blocking on other providers day by day, and
  when its host, certificate or DNS changed.
- **Sites, and why they fail**: false DNS answers, connections cut when they name the site, block
  pages, sites that refuse your country, or plain faults. A change counts after it was seen twice.
- **A list to start with**: about 400 sites in groups (social, messaging, AI, dev, news and so on),
  and a country's own sites for Iran. `nscli add --default` adds them to a list you already have.
- **Limits of your servers and domains**: requests per second, connections at once, largest upload,
  header and packet, fastest ping, open ports, TLS versions, and when the certificate and the domain
  run out. You hear about it when one of them changes.
- **Notifications** on the desktop when something important changes: `nscli watch on`.
- **Speed** at home and abroad, and your public address and provider.
- **History**: an hour to a year, and a list of everything that changed, with Shamsi dates in the panel.
- **From anywhere you have SSH**: `nscli connect my-server`, and all three programs show the
  server's data. No extra port, no extra password.
- **Keyboard first**: `hjkl`, `/` to search, groups, multi-select. `?` shows every key.

<table>
  <tr>
    <td colspan="2"><img src="docs/screenshots/panel-network.png" alt="The web panel"></td>
  </tr>
  <tr>
    <td colspan="2" align="center">The web panel</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/panel-country.png" alt="The whole country"></td>
    <td><img src="docs/screenshots/panel-site.png" alt="Everything about a site"></td>
  </tr>
  <tr>
    <td align="center">The whole country</td>
    <td align="center">Everything about a site</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/tui-sites.png" alt="Sites in nstui"></td>
    <td><img src="docs/screenshots/panel-server.png" alt="A server and its limits"></td>
  </tr>
  <tr>
    <td align="center">Sites in nstui</td>
    <td align="center">A server and its limits</td>
  </tr>
</table>

**[What everything means](docs/GUIDE.md)**: every page, word, test and limit, with pictures.

## Getting started

Download an archive from the [releases](https://github.com/hamwynp/nscli/releases), or build it
(Go 1.26 or newer):

```sh
git clone https://github.com/hamwynp/nscli.git
cd nscli
make install        # nscli and nstui, in ~/.local/bin
nstui --demo        # made-up data, to look around
```

### On a server

```sh
make deploy HOST=my-server     # builds for it, copies nscli there, starts it at boot
nscli connect my-server        # from now on, this computer shows that server's data
nscli add github.com wikipedia.org
nscli add --mine example.com   # your own: its limits are measured too
```

`my-server` is a name from your `~/.ssh/config`. The server needs Linux with systemd; root isn't
needed. To watch from this computer instead, run `nscli service install`, or just open `nstui`.

> [!IMPORTANT]
> `--mine` lets nscli send short bursts of requests to find a server's limits. Only mark servers
> that are yours. Other sites are only opened the way a browser would; `nscli limits` on one of them
> also pings it and looks for open ports, but never puts load on it.

### The web panel

`nscli panel` opens it in your browser, through SSH if you are connected to a server.

To reach it without SSH, set a password on the server with `nscli passwd`, then
`nscli service restart`. It answers at `https://<server>:5151` with a certificate it made itself, so the
browser warns the first time. If the server has a firewall, open TCP port 5151 in it.

## nscli

| Command | |
|---|---|
| `nscli status` | How the internet is now |
| `nscli country [section]` | Providers, ways out, DNS, clouds, apps |
| `nscli sites [search]` | The watched sites |
| `nscli site <host>` | Everything that can be found out about a site, listed or not |
| `nscli events [search]` | What changed, and when; `--important`, `--all`, `--full` for every site |
| `nscli watch [on\|off]` | Say so, or notify, when something important changes |
| `nscli add`, `remove`, `group`, `mine` | Change the list (`-` reads names from a file or pipe) |
| `nscli check <site>` | Look at a site now, step by step |
| `nscli limits <site>` | Measure a server's limits now |
| `nscli panel` | The web panel |
| `nscli connect <ssh name>` | Use another machine's daemon; `-` goes back to this one |
| `nscli service install` | Run the daemon at boot |

`--json` prints any of them for scripts.

## nstui

| Key | |
|---|---|
| `1` to `5` | Network, country, sites, servers, events |
| `j` `k`, `Ctrl+D` `Ctrl+U`, `gg` `G` | Move |
| `Enter` / `Esc` | Open, back |
| `/` | Search |
| `Tab` | Next group |
| `d` / `D` | Longer, shorter time range |
| `f`, `s` | Filter, sort |
| `v`, `Space` | Select |
| `a`, `x`, `y`, `m` | Add, remove, put in a group, mark as your own |
| `r`, `I`, `L` | Check now, find out everything again, measure the limits |
| `?` | All keys |

The panel uses the same ones, and they work on non-Latin keyboard layouts too.

## How it works

```
nstui ─┐
nscli ─┼─ JSON over a unix socket, or over ssh ── nscli serve ── SQLite
panel ─┘                                            │
                                                    └─ probes: DNS, TCP, TLS, HTTP, QUIC, ping
```

- **False DNS** is an answer that leads to a private or known block-page address, while DNS over
  HTTPS gives a real one.
- **Cut by name** means the secure connection dies with the site's name in it, while the same server
  answers to another name.
- **Put in on the way** is a false DNS answer that arrives much sooner than that server could reply.
- A value counts as odd or bad against its own middle of the last 30 days, and only when two
  measurements agree.
- Everything is in `~/.nscli`: `history.db` and `config.json` (how often to measure, how long to
  keep single checks; hourly numbers stay for good). Lists and history from before version 1 are
  taken over on the first start, and the old files are left alone.
- The daemon's socket belongs to your user only. The panel on the network needs its password, and
  slows down guessing.

### Who is asked

Besides the sites themselves, the daemon asks public services that need no account: RIPEstat for
routes, [IODA](https://ioda.inetintel.cc.gatech.edu) for outages, [OONI](https://ooni.org) for
volunteers' tests, and Team Cymru's DNS for who owns the networks that the listed sites are on (the
block of 256 addresses, not the site). When you open a site's page, its domain is also looked up at
the registry, at Cert Spotter or crt.sh, and at OONI, at most once a day. They see the daemon's
address, like any website does. `"publicRecords": false` in `config.json` switches all of this off,
and with it the parts of the country view that are seen from outside.

## Development

```sh
make test           # go vet and the tests
make build          # build/, and a copy in releases/<version>-<hash>/
make shots          # the screenshots above, from the demo data (needs tmux and chromium)
LIVE=1 go test -v -run Live ./internal/probe     # the probes against the real internet
```

| | |
|---|---|
| `internal/probe` | One measurement each |
| `internal/engine` | When to measure, and what counts as a change |
| `internal/db` | The history |
| `internal/server` | The API, the password, the web panel (plain JavaScript in `web/`) |
| `internal/client` | The way to the daemon: socket, SSH or demo |
| `internal/tui`, `cmd`, `nstui` | The terminal programs |

## Roadmap

See [docs/PLAN.md](docs/PLAN.md).

## Contributing

Issues and pull requests are welcome. Please run `make test` first.

## License

[MIT](LICENSE)
