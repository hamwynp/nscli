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

## v1.1 - "the whole country, and everything about a site"
- [x] Country view: seen from abroad, providers, carriers, ways out, distances, clouds, apps, DNS servers, root servers, ports
- [x] Every value judged against its usual one; two measurements before a change counts
- [x] Everything about a site, and events when its host, certificate, DNS, mail or registrar changes
- [x] Five more protocols: notifications, Telegram, WhatsApp, Signal, Tor
- [x] Important, normal and small changes; desktop notifications for the important ones
- [x] Old history files are taken over as they are

## v1.2
- [x] What has been blocked all along is grey; colour is for what changed in the last 7 days
- [x] A guide with pictures to every page, word, test and limit
- [x] How much data the measuring takes
- [x] No events when another copy of the same web server answers

## Next
- A webhook for changes
- Several daemons side by side, to compare providers or cities
- Export a time range as CSV
- Domestic references for more countries; only Iran has them so far

## Open decisions
- Publishing measurements for others to use: not now, they would show where you live
- A build of the panel that installs as an app: wait until someone asks
