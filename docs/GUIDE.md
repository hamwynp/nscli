# What everything means

Every page, word, test and limit. The pictures show made-up data.

- [Colours](#colours)
- [How a site is judged](#how-a-site-is-judged)
- [Network](#network)
- [What gets through](#what-gets-through)
- [Country](#country)
- [Sites](#sites)
- [One site](#one-site)
- [Limits](#limits)
- [Events](#events)
- [How often, and how much data](#how-often-and-how-much-data)

## Colours

Colour is for what is new. Where many sites have been blocked for years, that is the usual state, so
it is grey.

| | |
|---|---|
| **Green** | Works, or as usual |
| **Yellow** | Odd: partly, slower or fewer than usual. For a site: refused |
| **Orange** | Filtered, or the connection is down to the national network |
| **Red** | Bad: gone, or far from usual. For a site: unreachable |
| **Grey** | Limited, as usual: it was like this from the first look on, or for more than 7 days |

When something grey starts to work, or something green stops, it gets its colour back for 7 days and
an entry in the events.

A provider, a carrier or a route abroad never turns grey. If one is gone for a month, it is still bad.

## How a site is judged

nscli opens each site the way a browser does, in four steps. Where it stops decides the word.

![The four steps of a check](guide/check.svg)

| Word | Meaning | Whose doing |
|---|---|---|
| **open** | It loads. "Asks for a browser check first" counts as open | |
| **filtered** | There is proof of blocking: a false address, a cut connection or a block page | The network in between |
| **refused** | It answers, and turns your address away (403 or 451). Common with sanctions | The site |
| **unreachable** | No answer, and no proof of blocking. It may be a fault, or blocking that leaves no trace | Unknown |

A new status counts only after a second look two minutes later says the same.

## Network

![The Network page with numbers](guide/network.png)

1. **The connection now**, for how long, your provider and public address.
   Six well-known addresses abroad and six inside the country are asked every 30 seconds.

   | | |
   |---|---|
   | **Online** | More than half answer on both sides |
   | **Limited** | Half or fewer answer, abroad or inside |
   | **National network only** | Inside answers, nothing abroad does |
   | **Offline** | Nothing answers. The event says whether your router or the provider is silent |

2. **Time scale** of every chart: `d` is longer, `D` is shorter.
3. **Connection over time.** Each slice has the colour of its worst moment.
4. **Latency**: how long an answer takes. Abroad and inside are separate, because often only one of
   them suffers.
5. **Protocols**: see [what gets through](#what-gets-through).
6. **Interruptions**: every time it wasn't "online".
7. **Sites** by status, inside and abroad.
8. **Filtered sites abroad** over time. A jump means a new wave of blocking, or its end.
9. **Speed**, measured every 4 hours. Inside and abroad are separate: a good line with slow abroad
   points to the way out of the country.

## What gets through

Each kind of traffic is tried every 10 minutes, twice if it fails.

| Name | What is tried | What you notice when it is blocked |
|---|---|---|
| Honest DNS | Whether public DNS answers arrive unchanged | Blocked sites lead to a false address, whatever DNS server you set |
| DNS to abroad | Asking 8.8.8.8 | Foreign DNS servers can't be used |
| DNS over HTTPS | 1.1.1.1 or 8.8.8.8 over HTTPS | Secure DNS in browsers fails |
| DNS over TLS | Port 853 | Android's private DNS fails |
| Plain web | A page without encryption, unchanged | Pages are replaced on the way |
| Secure web | HTTPS to Google or Wikipedia | Almost nothing abroad works |
| HTTP/3 (QUIC) | UDP port 443 | Video and big sites are slower |
| Calls (STUN) | What calls use to find each other | Voice and video calls, games |
| SSH | Port 22 to GitHub or GitLab | Servers abroad, `git` over SSH |
| Sending mail | Port 587 | Mail apps can't send |
| Mail servers | Port 25 | Only matters for your own mail server. Most home lines block it |
| Time (NTP) | Google's or Cloudflare's clock | Clocks drift |
| Notifications | Google's and Apple's push servers | Phone notifications come late or not at all |
| Telegram, WhatsApp, Signal, Tor | Straight to their servers, without a proxy | The app needs a proxy or VPN |
| Ping | ICMP to abroad | Only tools notice |
| IPv6 | A connection to an IPv6 address | Nothing, as long as IPv4 works. Many providers don't offer it |

## Country

![The Country page with numbers](guide/country.png)

1. **All**, or only what is **not as usual**.
2. **New this week**: what changed in the last 7 days, with its usual value.
3. **Seen from abroad**, and the sections below it. Each row has a name, its last 48 hours, its value
   now and its state.
4. **Providers**. Here one lost two thirds of its networks: an outage, or a shutdown.
5. **Carriers abroad**.
6. **Clouds and big services**.
7. **Apps**, grey because they have been blocked all along.

"Usual" is the middle value of the last 30 days. A state changes only when two measurements agree.

| Section | What the number is | Odd | Bad | Every |
|---|---|---|---|---|
| **Seen from abroad** | | | | 10 min |
| Networks the world has a way to | Blocks of 256 addresses in the world's routing tables. A drop means the country is being cut off | below 95% of usual | below 80% | |
| Networks that answer pings | The same, by who really answers. Falls in power cuts too | below 85% | below 60% | |
| Delay from abroad | Time to addresses inside | above 1.35 times | above 2 times | |
| Packets lost from abroad | Share of pings that get no answer. A high number can be normal, only the change counts | above 1.4 times | above 2 times | |
| Google searches | Compared with the same hour on other days. Falls when people lose access | below 60% | below 30% | |
| Background traffic | Stray packets that reach abroad | below 30% | below 5% | |
| **Providers** | How many of a provider's networks the world can reach | below 90% | below 60% | 30 min |
| **Carriers abroad** | | | | 6 h |
| Networks on the internet | How many of the country's registered networks are online | below 97% | below 85% | |
| Each carrier | Its share of the ways out of the country | below 40% | below 10% | |
| **Ways out** | Time to a place abroad, and the networks crossed. A new first network abroad makes an event | | no answer | 20 min |
| **Distance to the world** | Ping to 17 places | above 1.5 times, or 40% lost | above 2.5 times, or no answer | 10 min |
| **Clouds and big services** | Time to connect to 25 services that other sites depend on | | can't be used | 30 min |
| **Apps, tested by volunteers** | Share of OONI's tests with signs of blocking, last 3 days | from 25% | from 60% | 3 h |
| **DNS servers** | Time to answer. Each is asked for an ordinary name and for ones that are often blocked | false or restricted answer | no answer | 30 min |
| **Root and country name servers** | Time to the servers that all of DNS depends on | empty answer | no answer | 1 h |
| **Ports to abroad** | Time to connect to 23 ports of one server | something nearer answers in its place | closed | 1 h |

Words in the details:

| | |
|---|---|
| **False answer 10.10.34.x** | The address of Iran's block page |
| **The restricted version** | The DNS server leads to YouTube's or Google's version for schools |
| **Put in on the way** | The false answer came much sooner than that server could reply, so something nearer sent it |
| **AS58224** | The number of a network on the internet. Each provider has one or more |

Apart from ways out, distances, clouds, DNS, name servers and ports, these numbers come from public
records (IODA, RIPEstat and OONI), so they are about the whole country and not only your line.

## Sites

![The Sites page with numbers](guide/sites.png)

1. **Search** by name or owner. The lists beside it narrow down by group and status.
2. **Status**: see [how a site is judged](#how-a-site-is-judged). Here discord.com still has its colour,
   because it was blocked this week.
3. **24 h**: how often it answered in the last day. A refusal counts as an answer.
4. **Latency**: time to connect.
5. **48 hours**, slice by slice.
6. **Why**: what the last look found.

| In the details | |
|---|---|
| loads (200), (301) | It works. The number is the web server's answer; 301 and 302 send you to another page |
| DNS gives a false answer | Blocked by name lookup. Honest DNS may be enough to open it |
| connections that name it are cut | Blocked by the name in the encrypted connection. Changing DNS doesn't help |
| a block page is put in its place | Blocked in an unencrypted page |
| the site turns this address away (403) | The site refuses |
| the site has a fault (502) | The site's own problem |
| its certificate … | It is out of date, for another name, or from an unknown issuer |

## One site

![A site's page with numbers](guide/server.png)

1. **Status**, for how long, why, on whose network, and its groups.
2. **Check now** takes the four steps again. **Measure limits** and **find out everything again** take
   up to a few minutes.
3. **Uptime**: the share of checks that got an answer.
4. **Latency**: a gap means no answer.
5. **Last look**: each step, how long it took and what came back.
6. **History**: every status it had.

Further down is everything else that could be found out. It is looked up when you open the page, at
most once a day.

| Section | What it tells you |
|---|---|
| Signs of blocking across the country | Volunteers' tests, day by day |
| Where it lives | Addresses, owner, place. "Route is signed" makes the address harder to hijack; "the world's big routers know it" should be close to 100% |
| Registration | Who sold the domain, since when, and when it ends. Yellow below 30 days |
| Certificate | Who vouches for it, and until when. Yellow below 14 days, red when something is wrong |
| Page | Title, redirects, size, timings, and what it is made with |
| Loads parts from | Other sites it needs. If one is blocked, the page looks broken although it is open |
| Protection | Safety settings of the site. Yellow is a missing one, and no danger to you |
| Headers | What the web server says about itself |
| What DNS servers say | The same question to several servers, inside and abroad. Red is a false answer |
| DNS records | Everything published under the name, and how long others may keep it |
| The way there | Router by router. "Silent" routers are normal |
| On other providers, last 30 days | Whether it is blocked elsewhere too. Yellow from 20% of the tests, red from 60% |
| Other names of the domain | Found in public certificate logs |
| Gaps | What couldn't be found out this time |

## Limits

Measured once a day for servers marked as your own, and for any other site when you ask. The tests
with load run **only on your own servers**.

| Limit | How it is measured | Where the test stops |
|---|---|---|
| **Requests** per second | 2, 5, 10, 20, 40, then 80 a second, for 3 seconds each. The result is the last step where at most 1 in 20 failed and answers stayed quick | 80 |
| **Connections at once** | Opens 16 more at a time and counts how many stay | 256 |
| **Request header** | Larger and larger headers | 128 KB |
| **Upload** | Says how large an upload would be, and sees whether the server agrees. Nothing that large is sent | 1 GB |
| **Fastest ping** | From 20 to 500 pings a second, until answers go missing | every 2 ms |

"Or more" means the test stopped there, not the server. These need no load:

| | |
|---|---|
| **Ping, jitter, loss** | Time to answer, how much it varies, and how much gets lost |
| **Largest packet** | 1500 bytes is normal. Less often means a tunnel or a VPN on the way |
| **Open ports** | Of 60 well-known ones. Close what you don't need |
| **Web** | Software, HTTP versions, compression, whether HTTP leads to HTTPS |
| **Certificate, domain** | When each ends. You get an event before that |
| **Mail protection** | SPF and DMARC: whether others can send mail in your name |

## Events

![The Events page with numbers](guide/events.png)

1. **Search** in all events.
2. **Kind** of change.
3. **Importance**. Notifications (`nscli watch on`) are for important ones only.
4. **Day**, in both calendars.
5. **The change**. Click it, or press Enter, to open the site or thing.

Sites that changed the same way within 15 minutes are one line, which unfolds to all of them: when,
why, on whose network, and how each is doing by now. The networks are counted on the line itself. "16
Akamai, 9 Amazon" means that two networks went away, and not 25 sites on their own. In the terminal
it is Enter in `nstui`, and `nscli events --full`.

| Importance | |
|---|---|
| **Important** | The connection, a kind of traffic, your own servers, and the country's outside view, providers, carriers and apps when they turn bad or recover |
| **Normal** | Other sites, your address, limits, and everything else about the country |
| **Small** | A site moved to another network, or got another certificate issuer or server software |

## How often, and how much data

| | Every |
|---|---|
| Connection | 30 seconds |
| Each site, quickly: name and connection | 10 minutes |
| Each site, in full | 3 hours |
| What gets through | 10 minutes |
| Speed | 4 hours |
| Limits of your own servers | 24 hours |

`nscli status` shows how much data it has used since it started. To use less, raise `quickMinutes`,
`fullMinutes` or `speedHours` in `~/.nscli/config.json` (`"speedHours": 0` turns speed tests off), or
watch fewer sites.
