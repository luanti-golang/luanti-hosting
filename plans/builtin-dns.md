# Built-in DNS server instead of the Hetzner API

Status: assessment, not scheduled. Date: 2026-12-04.

## Question

Should the manager serve DNS itself, as the authoritative nameserver for `SERVER_DOMAIN_SUFFIX`,
in place of the Hetzner API integration? The parent zone would then need only an NS record that
delegates to it.

## Verdict

It is workable, but it should not simply replace the Hetzner provider. The code is small. The real
cost is availability: game addresses would stop resolving whenever the manager is down, and today
they do not depend on the manager at all. It is a good idea only if that is dealt with, preferably
by having the relays serve the zone (see [Variant: relays as nameservers](#variant-relays-as-nameservers)).

## Current state

- `manager/dns` has a `Provider` interface (`List`, `Ensure`, `Delete`) with a `hetzner`
  implementation (hcloud-go, Cloud API zones) and a `none` implementation.
- `Core.DesiredDNSRecords` (`manager/core/dns.go`) builds the whole set from the database: A/AAAA
  `{relay}.relay{suffix}` per relay and a CNAME `{dns_name}{suffix}` per server.
  `ReconcileDNS` diffs that set against the provider every 5 minutes and right after a change.
- Records are created with a TTL of 300 s.
- Production (`hosting.luanti.ch`) runs `DNS_PROVIDER=none` with
  `SERVER_DOMAIN_SUFFIX=.hosting.luanti.ch` and a wildcard record set by hand. The manager itself
  is served at `hosting.luanti.ch`.

## Implementation effort

Small, about 300 lines plus tests with `github.com/miekg/dns`. The server answers straight from
`DesiredDNSRecords`, ideally from a snapshot rebuilt on the existing DNS trigger, so nothing is
listed, diffed or labelled. It needs:

- SOA and NS records at the zone's top
- A, AAAA and CNAME answers; it could also return the relay's A/AAAA directly instead of a CNAME
- NXDOMAIN for unknown names inside the zone, REFUSED for names outside it
- UDP and TCP listeners, IPv4 and IPv6
- an SOA serial that increases whenever the record set changes

It fits as another provider, `DNS_PROVIDER=builtin`, next to `hetzner` and `none`.

## Gains

- **Instant updates.** A relay move or a new server shows up in DNS as soon as the database
  changes: no API call, no wait for the 5-minute reconcile.
- **No outside dependency.** No Hetzner token, rate limits, API failures or tie to one DNS
  provider.
- **One lookup fewer** for players if A/AAAA is answered directly instead of a CNAME.
- **Simpler tests.** No external API to fake.

## Problems

### 1. The manager becomes a single point of failure for DNS

This is the main objection. Relays and nodes keep serving players while the manager is down, and
Hetzner keeps answering DNS. With the manager as the only nameserver, any outage longer than the
TTL means players cannot resolve server addresses although the relays are healthy. Longer TTLs
only push the problem back, and they slow down relay moves. Most registries also expect at least
two nameservers per zone.

### 2. Zero-downtime deploys

The deploy uses `docker rollout`, which runs two manager containers for a short time, so both
cannot bind host port 53. Options: UDP and TCP `:53` entrypoints on the Traefik in front of the
manager (Traefik can route both), or DNS as a separate process.

### 3. What gets delegated in production

An NS record for `hosting.luanti.ch` hands over the whole subtree, including the manager's own
name, so the manager would have to serve its own address record. That works but is circular.
Options:

- Move servers under a deeper name such as `.srv.hosting.luanti.ch` and delegate only that.
  Existing server addresses change.
- Let the manager also serve `hosting.luanti.ch` itself.

The nameserver's own name (for example `ns1.luanti.ch`) should sit outside the delegated zone;
otherwise the parent zone also needs a glue A/AAAA record for it.

### 4. Abuse

A public authoritative server attracts DNS amplification attacks. It needs REFUSED for anything
outside the zone, no ANY answers, small responses and per-source-IP rate limiting.

### 5. Operations

UDP/TCP 53 has to be open on the manager host, and DNS should be monitored next to the HTTP health
check.

## Variant: relays as nameservers

Relays are public, already pull their desired state from the manager, and are the data plane. The
manager would add the full zone to each relay's desired state, and two or more relays would answer
as the zone's nameservers. DNS is then up exactly when the data plane is up, and a manager outage
no longer matters for players.

Downsides:

- Port 53 on relay hosts can clash with systemd-resolved; bind the public IP explicitly.
- The NS records in the parent zone name specific relays and must be updated by hand when the set
  of DNS-serving relays changes.
- Every DNS-serving relay knows every server name and relay address. These are public via DNS
  anyway.

## Recommendation

1. Nothing is urgent: with one relay, `none` plus a hand-made wildcard works.
2. Once there are several relays and records should be managed automatically, add the server as
   `DNS_PROVIDER=builtin`. Keep the Hetzner provider; it remains the right choice without a
   second nameserver.
3. Prefer serving the zone from the relays. If it is served from the manager instead, document that
   DNS goes down with the manager, use TTLs of about an hour, and route `:53` through Traefik.
