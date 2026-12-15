# chrony

The `chrony` request type asks chronyd, the NTP daemon of most Linux
distributions, how it keeps the time, as `chronyc tracking`, `sources`,
`sourcestats` and `serverstats` do: the system clock's offset from the
NTP time, its frequency error and skew, the reference it follows, its
stratum and leap status, each source's state, reachability and last
measurement, and the packets chronyd served. It is what chrony_exporter
and the OpenTelemetry Collector's chrony receiver read, from the same
exporter as everything else: an alert on a host whose clock drifts, or
that lost its sources, is a rule over its series.

Where the [`ntp`](NTP.md) type asks an NTP server for the time and works
out the exporter's offset from it, `chrony` asks chronyd for its own view:
how far the host it runs on is from the time, and why.

The type is opt-in: the default build and the published image leave it out
(see [Building with chrony](#building-with-chrony)).

## Building with chrony

`OPT_IN_REQUEST_TYPES` lists, comma-separated, the opt-in types that a
build adds:

```sh
make build OPT_IN_REQUEST_TYPES=chrony              # bin/prometheus-universal-exporter
docker build --build-arg OPT_IN_REQUEST_TYPES=chrony -t exporter:chrony .
go build -tags "$(sh tools/request-type-tags.sh '' '' chrony)" .
```

The build tag is `request_type_chrony`. A build without the type refuses a
configuration with a `chrony` collector at startup, on a reload and with
`--dry-run`, and the error says how to build one that has it.
It uses only the standard library and adds no dependency.

## A collector

```yaml
collectors:
  - name: chrony
    request:
      type: chrony
      reports: [tracking, sources]
    transform:
      type: jq
    metrics:
      - name: chrony_tracking_system_time_seconds
        expression: .tracking.system_time_seconds
      - name: chrony_tracking_last_offset_seconds
        expression: .tracking.last_offset_seconds
      - name: chrony_tracking_rms_offset_seconds
        expression: .tracking.rms_offset_seconds
      - name: chrony_tracking_frequency_ppms
        expression: .tracking.frequency_ppm
      - name: chrony_tracking_skew_ppms
        expression: .tracking.skew_ppm
      - name: chrony_tracking_root_delay_seconds
        expression: .tracking.root_delay_seconds
      - name: chrony_tracking_root_dispersion_seconds
        expression: .tracking.root_dispersion_seconds
      - name: chrony_tracking_stratum
        expression: .tracking.stratum
      - name: chrony_tracking_leap_status
        expression: .tracking.leap_status
      - name: chrony_tracking_info
        expression: "1"
        labels:
          - name: tracking_ref_id
            expression: .tracking.reference_id
          - name: tracking_name
            expression: .tracking.reference_name
      - name: chrony_sources_last_sample_offset_seconds
        items: .sources[]
        expression: .offset_seconds
        labels:
          - name: source_name
            expression: .name
          - name: source_state
            expression: .state
      - name: chrony_sources_last_sample_error_margin_seconds
        items: .sources[]
        expression: .error_seconds
        labels:
          - name: source_name
            expression: .name
      - name: chrony_sources_stratum
        items: .sources[]
        expression: .stratum
        labels:
          - name: source_name
            expression: .name
      - name: chrony_sources_reachability
        items: .sources[]
        expression: .reachability
        labels:
          - name: source_name
            expression: .name
```

```text
/probe?collector=chrony&target=localhost
```

asks the chronyd of the exporter's own host, over UDP to its command port.
The series are named as chrony_exporter names them, so its dashboards and
alerts read them.

| Key | Default | Notes |
| --- | --- | --- |
| `type` | — | **Required.** `chrony`. |
| `reports` | `[tracking]` | What a scrape asks for, each once: `tracking`, `sources`, `sourcestats` and `serverstats`, which chronyd answers over its Unix socket alone. See [The document](#the-document). |
| `unix_socket` | — | The absolute path of chronyd's Unix socket, such as `/var/run/chrony/chronyd.sock`, asked in place of its command port. See [Over the Unix socket](#over-the-unix-socket). |
| `allowed_targets`, `denied_targets` | — | The hosts the collector may and may not reach, as for [any type that reaches a host](REQUESTS-CONNECTIONS.md#restricting-targets). |

A probe takes `timeout` and `param_<name>` parameters for the collector's
[label values](REQUESTS-PATH-PARAMETERS.md#in-label-values). The decoder is
`json`; use `jq`, `yq` or `python`.

## The target

A target is chronyd's host: `host`, `host:port` or `chrony://host:port`,
port 323, chronyd's command port, when it names none, such as `localhost`
or `chrony://[::1]:323`. A target with a path, a user, a query or another
scheme is refused with `400` before anything is sent. Logs and labels show
`chrony://host:port`.

chronyd answers its command port on localhost alone unless its
`bindcmdaddress` says otherwise, and answers only the hosts its `cmdallow`
lets in; it drops the rest without a word, so a scrape of a host it does not
let in fails at its deadline. An exporter that runs beside chronyd, as a
DaemonSet with the host's network, asks `localhost`.

## Over the Unix socket

`unix_socket` makes the scrape go to chronyd's Unix socket instead of its
command port, for chronyd's `serverstats`, which it answers there alone,
and for a chronyd whose command port is off (`cmdport 0`). It is set only in
the configuration, checked as an
[`http` collector's](REQUESTS-CONNECTIONS.md#over-a-unix-socket) is: no
probe parameter, static target or `defaults` block sets it. The target then
names the service, such as `localhost`, and is never dialed;
`allowed_targets` and `denied_targets` apply to it as written. Logs and
labels show `unix://` and the socket's path.

```yaml
    request:
      type: chrony
      unix_socket: /var/run/chrony/chronyd.sock
      reports: [tracking, serverstats]
```

chronyd answers to a socket of the asker's own, as chronyc's: the exporter
binds one beside chronyd's, in its directory, `pue-chrony-<random>.sock`,
lets chronyd's user write to it, and removes it when the scrape ends, as
chronyc binds one there. chronyd sends its reply to that path as it sees
it, so in a container mount chronyd's directory, such as `/var/run/chrony`
from the host, at the same path and writable: a socket in the container's
own `/tmp` is one chronyd on the host could not answer. The directory
belongs to chronyd's user (`chrony` or `_chrony`) and is closed to others,
so the exporter runs as root or as that user, as chronyc must.

## The document

A scrape hands the transforms one JSON document, of a key for each report
asked and `duration_seconds`, how long the scrape took. Times are in
seconds and frequencies in parts per million, as chronyd keeps them; the
names are chronyc's.

```json
{
  "tracking": {
    "reference_id": "C0000207", "reference_name": "192.0.2.7", "address": "192.0.2.7",
    "stratum": 3, "leap_status": 0, "leap_status_name": "normal", "synchronised": true,
    "reference_time": 1700000000.5, "reference_time_rfc3339": "2023-11-14T22:13:20.5Z",
    "system_time_seconds": 0.000244, "last_offset_seconds": -0.000122, "rms_offset_seconds": 0.000488,
    "frequency_ppm": -12.5, "residual_frequency_ppm": 0.002, "skew_ppm": 0.25,
    "root_delay_seconds": 0.0078, "root_dispersion_seconds": 0.0039, "update_interval_seconds": 64
  },
  "sources": [
    {"address": "192.0.2.7", "name": "ntp.example.com", "mode": "server", "mode_symbol": "^",
     "state": "selected", "state_symbol": "*", "selected": true, "stratum": 2,
     "poll": 6, "poll_seconds": 64, "reachability": 255, "reachability_octal": "377",
     "since_sample_seconds": 17, "original_offset_seconds": 0.000488, "offset_seconds": 0.000244,
     "error_seconds": 0.0156},
    {"address": "", "name": "GPS", "mode": "refclock", "state": "unselected", "since_sample_seconds": null, "...": "..."}
  ],
  "sourcestats": [
    {"reference_id": "C0000207", "address": "192.0.2.7", "name": "ntp.example.com",
     "samples": 12, "runs": 5, "span_seconds": 640, "std_dev_seconds": 0.000122,
     "residual_frequency_ppm": -0.5, "skew_ppm": 1.5, "offset_seconds": 0.000244, "offset_error_seconds": 0.00098}
  ],
  "serverstats": {"ntp_hits": 1042, "ntp_drops": 0, "cmd_hits": 87, "cmd_drops": 0, "log_drops": 0, "...": 0},
  "duration_seconds": 0.0008
}
```

- `tracking` is `chronyc tracking`'s. `system_time_seconds` is how far the
  system clock is from the NTP time, positive when it is slow, as chronyc's
  "System time" says; `last_offset_seconds` the offset at the last clock
  update, and `rms_offset_seconds` the long-term average of the offsets.
  `frequency_ppm` is the rate the system clock would be wrong at without
  chronyd's correction, positive when it is fast. `reference_id` is the
  reference's id in hexadecimal, and `reference_name` its address, or a
  reference clock's name, such as `GPS`. `leap_status` is 0 `normal`, 1
  `insert second`, 2 `delete second` or 3 `not synchronised`, and
  `synchronised` is false only for 3. `reference_time` is when the clock
  was last updated, left out before the first.
- `sources` are `chronyc sources`', each source chronyd has: an NTP
  `server` or `peer`, named as the configuration names it (a pool's name for
  a pool's server), or a reference clock (`refclock`), named by its id and
  of no address. An NTP source whose name chronyd has not resolved to an
  address yet is left out, as chronyc leaves it out unless asked with
  `-a`. `state` is chronyd's, with the symbol chronyc shows in
  `state_symbol`: `selected` (`*`, the source the clock follows),
  `unselected` (`+`, combined with it), `selectable` (`-`, acceptable but
  not combined), `falseticker` (`x`), `jittery` (`~`) or `nonselectable`
  (`?`, such as one not yet reached); `mode_symbol` is `^` for a server,
  `=` for a peer and `#` for a reference clock. `reachability` is the
  register of the last eight polls, one bit each, as a number and in octal
  as chronyc shows it.
  `offset_seconds` is the last sample's offset, `original_offset_seconds`
  before chronyd's slewing since, and `error_seconds` its margin;
  `since_sample_seconds` is null for a source not yet sampled.
- `sourcestats` are `chronyc sourcestats`': each source's samples, the runs
  of their residuals, the span they cover, their standard deviation and the
  offset and frequency chronyd estimates of the source.
- `serverstats` are `chronyc serverstats`' counters, of the NTP packets
  (`ntp_hits`, `ntp_drops`), NTS-KE connections (`nke_*`), command packets
  (`cmd_*`) and the client log records dropped, with chrony 4.2's
  interleaved packets and timestamps held and chrony 4.4's timestamp
  sources, each named as chronyd names it. An older chronyd answers fewer,
  and the others are left out.

A source chronyd drops while a scrape asks for its sources is left out of
`sources`. A scrape asks for at most 256 sources.

## Static targets

A [static target](STATIC-TARGETS.md) of a `chrony` collector is chronyd's
host, written as a probe's target is. Its `request` may set `timeout`. A
`discovered_targets` entry finds the hosts with any source, such as
`kubernetes` or `dns_sd`, each address a target with the port it was found
at, so the source gives chronyd's command port: an SRV record of port 323,
or `dns_sd`'s `port: 323` with `A` records. With `unix_socket` the target
names the service alone.

## Limits

A scrape ends at its deadline: the probe's `timeout` or the scrape timeout,
or 30 seconds when it has neither. Each report is one command, and
`sources` and `sourcestats` one of each source and one more of the source's
name, each sent after the one before was answered; chronyd answers each at
once. A command unanswered within a second is sent again, as chronyc sends
it, until the deadline.

## Errors and self-metrics

chronyd's refusal fails the scrape, naming the command and its status:

```text
localhost:323 refused SERVER_STATS with status 2: it is not authorised: chronyd answers it over its Unix socket alone
```

So do a reply of another protocol version than 6 (chrony 1.29.1 and
later), one too short for its type, and no reply before the deadline,
which says how many times the command was sent and how many datagrams that
were not its reply were ignored; a datagram of another command or sequence
number is ignored, since it may be forged.

With the `types.chrony` [self-metric group](SELF-METRICS.md#groups), on by
default, `http_exporter_chrony_requests_total` counts the commands sent,
each one sent again counted, and `http_exporter_chrony_resends_total`
those sent again; `web.self_metrics.groups.types: {chrony: false}` switches
them off. With `web.self_metrics.groups.per_request`, a scrape is labelled
with its target's URL and `QUERY`.

A debug run's timeline, and a trace exported over [OTLP](OTLP.md), show
each command as a request of its own, `TRACKING`, `N_SOURCES`,
`SOURCE_DATA`, `NTP_SOURCE_NAME`, `SOURCESTATS` and `SERVER_STATS`, with
what chronyd answered; `TRACKING`'s span tells `chrony.stratum` and
`chrony.system_time_seconds`, and `N_SOURCES`' `chrony.sources`. A command
lasts until its reply came: a `SOURCE_DATA` whose source is named by the
`NTP_SOURCE_NAME` after it ends before that one begins. A command sent again
before its reply came says how many times it was sent, `(sent 2 times)`,
and its span tells `chrony.request.resend_count`.

## Limitations

- The monitoring commands alone: nothing is changed, and the commands that
  need chronyd's authority, but `serverstats`, are not sent.
- `chronyc clients`, `ntpdata`, `selectdata`, `authdata` and `activity`
  are not asked.
- chronyd's command protocol version 6, of chrony 1.29.1 and later;
  `serverstats` of chrony 2.3 and later.

## Troubleshooting

- **`no reply to TRACKING from host:323, sent 30 times, before the
  deadline; chronyd drops the commands of a host its cmdallow does not let
  in`**: chronyd is not listening on that address (`bindcmdaddress`), does
  not let the exporter's host in (`cmdallow`), or a firewall drops UDP port
  323. Asked from its own host, `localhost` works by default.
- **`connection refused`**: nothing listens on the port; chronyd's
  `cmdport` may be 0 or another port.
- **`refused SERVER_STATS with status 2`**: `serverstats` needs
  `unix_socket`.
- **`permission denied`** over the Unix socket: run the exporter as root or
  as chronyd's user, which may write in chronyd's directory.
- **`no such file or directory`** over the Unix socket: chronyd is not
  running, makes its socket elsewhere (`bindcmdaddress`), or its directory
  is not mounted where the exporter runs.
- **`no reply to TRACKING from /var/run/chrony/chronyd.sock`**: in a
  container, chronyd's directory is not mounted at the same path, writable,
  so chronyd cannot answer the exporter's socket.

## Specification

This is the `chrony` request type's section of § 5.1 of the [exporter
specification](SPECIFICATION-EXPORTER.md), on the type's own page, so that a
change to the type is a change to this page. Everything the request types
share — the registry and the rules every type is held to (§ 5.1), building
without a type, decoding, transforms, error policies, limits, caching,
static targets and exposition — is in the exporter specification, and a
section number here, such as § 42.14, is one of its sections. The sections
above are what a user reads of the type; this one holds what an
implementation MUST do.

A `chrony` collector asks chronyd, over its command protocol, version 6,
for the reports it lists, and hands what chronyd answered to the
transforms as a JSON document. It MUST need no module beyond the standard
library, MUST be opt-in (`request_type_chrony`), and MUST send no command
but `N_SOURCES` (14), `SOURCE_DATA` (15), `TRACKING` (33), `SOURCESTATS`
(34), `SERVER_STATS` (54) and `NTP_SOURCE_NAME` (65).

| Key | Default | Rule |
| --- | --- | --- |
| `reports` | `[tracking]` | One or more of `tracking`, `sources`, `sourcestats` and `serverstats`, each once; `serverstats` only with `unix_socket`. |

Of the common part it takes `unix_socket`, `allowed_targets` and
`denied_targets`; a static target's request block takes `timeout`.

- A target MUST be `host`, `host:port` or `chrony://host:port`, port 323.
  Anything else MUST be refused, a probe's with `400` before anything is
  sent. Without `unix_socket`, the commands MUST go over UDP to the target,
  its name and address held to the target lists; with it, to the socket,
  from a socket the exporter binds in the socket's directory, lets chronyd
  write to and removes after the scrape, the target never dialed and held
  to the lists by its name as written.
- A command MUST be the version 6, the packet type 1, two zeros, the
  command, the attempt, counted up from 0 each time it is sent again, a
  random sequence number and eight zeros, then its data, and MUST be padded
  with zeros to the length of the longest reply it may be answered with.
- A datagram shorter than a reply's header, not a reply (packet type 2), or
  of another command or sequence number, MUST be passed over. A reply of
  another version, of a status other than 0, of a type the command is not
  answered with or too short for its type MUST fail the scrape, naming the
  command; but status 4, no such source, to `SOURCE_DATA`, `SOURCESTATS` or
  `NTP_SOURCE_NAME` MUST leave the source out, or its name the address. A
  command unanswered within a second MUST be sent again until the deadline.
- `sources` and `sourcestats` MUST ask `N_SOURCES` and then each index,
  at most 256, and each NTP source's name with `NTP_SOURCE_NAME`, once a
  scrape. A source of `SOURCE_DATA`'s mode 2 MUST be named by its address
  read as a reference id, of no address, and one of `SOURCESTATS` of no
  address by its reference id; a source whose address is of the id family,
  an NTP source not resolved yet, MUST be left out, and no name asked of a
  reference clock. `SERVER_STATS` MUST be read in each of its replies, 14,
  22, 24 and 25, the last of 64-bit counters. chrony's 32-bit
  floating-point numbers MUST be read as `UTI_FloatNetworkToHost` reads
  them, and a Timespec of high seconds `0x7fffffff` as of none.
- The deadline MUST bound the whole scrape, 30 seconds when none is set. The
  per-request `url` label MUST be `chrony://host:port`, or `unix://` and
  the socket's path, and `http_method` `QUERY`. A trace MUST show each
  command as a request, `TRACKING`'s telling `chrony.stratum` and
  `chrony.system_time_seconds` and `N_SOURCES`' `chrony.sources`, ending
  at its reply, and one sent more than once with how many times and
  `chrony.request.resend_count`.
