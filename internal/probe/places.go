package probe

// What is watched about a country's network. All of it can be checked from one line in the country
// or read from public records.

// Provider is a network that matters inside the country.
type Provider struct {
	AS         int
	Name, Note string
}

// Resolver is a DNS server people use.
type Resolver struct {
	IP, Name string
	Inside   bool
}

// Resolvers everybody everywhere uses; a country's own come from Countries.
var worldResolvers = []Resolver{
	{"8.8.8.8", "Google", false},
	{"1.1.1.1", "Cloudflare", false},
	{"9.9.9.9", "Quad9", false},
	{"208.67.222.222", "OpenDNS", false},
	{"4.2.2.4", "Level 3", false},
	{"94.140.14.14", "AdGuard", false},
}

// ResolversFor lists the country's own first.
func ResolversFor(country string) []Resolver {
	return append(append([]Resolver{}, Countries[country].Resolvers...), worldResolvers...)
}

type place struct{ id, name, note, target string }

// Hosting centres around the world that answer pings.
var regions = []place{
	{"russia", "Russia", "Moscow", "www.yandex.ru"},
	{"armenia", "Armenia", "Yerevan", "www.armentel.com"},
	{"sweden", "Sweden", "Stockholm", "sto-se-ping.vultr.com"},
	{"germany", "Germany", "Frankfurt", "fra-de-ping.vultr.com"},
	{"netherlands", "Netherlands", "Amsterdam", "ams-nl-ping.vultr.com"},
	{"france", "France", "Paris", "par-fr-ping.vultr.com"},
	{"poland", "Poland", "Warsaw", "waw-pl-ping.vultr.com"},
	{"spain", "Spain", "Madrid", "mad-es-ping.vultr.com"},
	{"israel", "Israel", "Tel Aviv", "tlv-il-ping.vultr.com"},
	{"india", "India", "Mumbai", "bom-in-ping.vultr.com"},
	{"singapore", "Singapore", "", "sgp-ping.vultr.com"},
	{"japan", "Japan", "Tokyo", "hnd-jp-ping.vultr.com"},
	{"us-east", "United States, east", "New Jersey", "nj-us-ping.vultr.com"},
	{"us-west", "United States, west", "Los Angeles", "lax-ca-us-ping.vultr.com"},
	{"brazil", "Brazil", "São Paulo", "sao-br-ping.vultr.com"},
	{"south-africa", "South Africa", "Johannesburg", "jnb-za-ping.vultr.com"},
	{"australia", "Australia", "Sydney", "syd-au-ping.vultr.com"},
}

// The networks much of the web runs on: when one is out of reach, thousands of sites are.
var hosting = []place{
	{"cloudflare", "Cloudflare", "CDN", "cdnjs.cloudflare.com"},
	{"akamai", "Akamai", "CDN", "www.akamai.com"},
	{"fastly", "Fastly", "CDN", "www.fastly.com"},
	{"cloudfront", "Amazon CloudFront", "CDN", "d1.awsstatic.com"},
	{"bunny", "Bunny", "CDN", "bunny.net"},
	{"aws", "Amazon AWS", "cloud", "ec2.eu-central-1.amazonaws.com"},
	{"google", "Google Cloud", "cloud", "storage.googleapis.com"},
	{"azure", "Microsoft Azure", "cloud", "management.azure.com"},
	{"oracle", "Oracle Cloud", "cloud", "objectstorage.eu-frankfurt-1.oraclecloud.com"},
	{"hetzner", "Hetzner", "servers", "fsn1-speed.hetzner.com"},
	{"ovh", "OVH", "servers", "proof.ovh.net"},
	{"digitalocean", "DigitalOcean", "servers", "fra1.digitaloceanspaces.com"},
	{"linode", "Linode", "servers", "eu-central-1.linodeobjects.com"},
	{"vultr", "Vultr", "servers", "fra-de-ping.vultr.com"},
	{"vercel", "Vercel", "websites", "cname.vercel-dns.com"},
	{"netlify", "Netlify", "websites", "www.netlify.com"},
	{"github", "GitHub Pages", "websites", "pages.github.com"},
	{"google-fonts", "Google Fonts", "parts of websites", "fonts.googleapis.com"},
	{"jsdelivr", "jsDelivr", "parts of websites", "cdn.jsdelivr.net"},
	{"npm", "npm registry", "software", "registry.npmjs.org"},
	{"docker", "Docker Hub", "software", "registry-1.docker.io"},
	{"pypi", "PyPI", "software", "pypi.org"},
	{"debian", "Debian packages", "software", "deb.debian.org"},
	{"play", "Google Play", "apps", "play.google.com"},
	{"apple", "Apple", "apps", "www.apple.com"},
}

// The ways out that are followed router by router.
var paths = []place{
	{"cloudflare", "Cloudflare", "1.1.1.1", "1.1.1.1"},
	{"google", "Google", "8.8.8.8", "8.8.8.8"},
	{"quad9", "Quad9", "9.9.9.9", "9.9.9.9"},
	{"germany", "Germany", "Frankfurt", "fra-de-ping.vultr.com"},
	{"us", "United States", "New Jersey", "nj-us-ping.vultr.com"},
	{"asia", "Singapore", "", "sgp-ping.vultr.com"},
}

// The thirteen root servers: the whole DNS begins here.
var roots = []struct{ letter, ip string }{
	{"a", "198.41.0.4"}, {"b", "170.247.170.2"}, {"c", "192.33.4.12"}, {"d", "199.7.91.13"}, {"e", "192.203.230.10"},
	{"f", "192.5.5.241"}, {"g", "192.112.36.4"}, {"h", "198.97.190.53"}, {"i", "192.36.148.17"}, {"j", "192.58.128.30"},
	{"k", "193.0.14.129"}, {"l", "199.7.83.42"}, {"m", "202.12.27.33"},
}

// portquiz.net answers on every port there is.
const portHost = "portquiz.net"

var ports = []struct {
	port int
	name string
}{
	{21, "FTP"}, {22, "SSH"}, {25, "Mail servers"}, {80, "Web"}, {110, "Mail (POP3)"}, {143, "Mail (IMAP)"}, {443, "Secure web"},
	{465, "Sending mail"}, {587, "Sending mail"}, {853, "DNS over TLS"}, {993, "Mail (IMAPS)"}, {1194, "OpenVPN"}, {1723, "PPTP"}, {1935, "Live video"},
	{3389, "Remote desktop"}, {5060, "Internet calls (SIP)"}, {5222, "Chat (XMPP)"}, {5228, "Android notifications"}, {6881, "BitTorrent"}, {8080, "Web, other port"},
	{8443, "Secure web, other port"}, {9001, "Tor"}, {51820, "WireGuard's port"},
}

// OONI's tests of apps and ways around blocking.
var apps = []struct{ test, name, note string }{
	{"web_connectivity", "Websites", "all pages that volunteers tried"},
	{"telegram", "Telegram", "messenger"},
	{"whatsapp", "WhatsApp", "messenger"},
	{"signal", "Signal", "messenger"},
	{"facebook_messenger", "Messenger", "messenger"},
	{"tor", "Tor", "way around blocking"},
	{"psiphon", "Psiphon", "way around blocking"},
}
