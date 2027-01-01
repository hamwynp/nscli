# Plan

## v1.0 - "what is wrong with the internet, and since when"
- [x] A daemon that measures around the clock, with the history in SQLite
- [x] The connection: references abroad and at home; online, limited, national only, offline
- [x] 14 protocols, speed, public address and provider
- [x] Sites: false DNS, cut by name, block page, refused, unreachable; two looks before a change counts
- [x] Limits of servers and domains; load tests only on your own
- [x] Events for every change, folded when many sites change at once
- [x] nstui: network, sites, servers, events; groups, search, sort, multi-select
- [x] Web panel: same pages, dark and light, phone width, tables behind every chart, Shamsi dates
- [x] One daemon for all devices, over SSH; the panel on the network with a password
- [x] Takes over lists and history from before version 1
- [x] `--demo`, `--json`, tests, CI, draft releases on tags

## Next
- Notifications (desktop, or a webhook) when the connection changes or a certificate is about to end
- Several daemons side by side, to compare providers or cities
- Export a time range as CSV
- Domestic references for more countries; only Iran has them so far

## Open decisions
- Publishing measurements for others to use: not now, they would show where you live
- A build of the panel that installs as an app: wait until someone asks
