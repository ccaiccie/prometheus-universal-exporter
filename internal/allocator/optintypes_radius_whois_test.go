//go:build request_type_radius && request_type_whois

package allocator

import "testing"

// The allocator, built with the opt-in radius and whois types as the
// exporters it serves are, takes their collectors, static targets and
// probe jobs: a RADIUS server and a domain are targets it allocates as any
// other, the files a radius collector names are the replicas', and a whois
// target that is a URL is refused.
func TestTheAllocatorTakesRADIUSAndWhoisCollectors(t *testing.T) {
	targets := "interval: 12h\ntargets:\n  - name: radius_1\n    collector: login\n    target: radius1.example.com\n  - name: example\n    collector: domain\n    target: "
	checkAllocatorTakes(t, optInInputs{
		collectors: `collectors:
  - name: login
    request:
      type: radius
      secret_file: MISSING/secret
      username: monitor
      password_file: MISSING/password
    transform: {type: jq}
    metrics:
      - name: radius_accepted
        expression: .accepted
  - name: domain
    cache: {ttl: 12h}
    request:
      type: whois
    transform: {type: jq}
    metrics:
      - name: domain_expiry_timestamp_seconds
        expression: .expires_timestamp_seconds
`,
		targets: targets + "example.com\n",
		probes:  "probe_jobs:\n  - name: domains\n    collector: domain\n    targets: [example.org, example.net]\n  - name: radius\n    collector: login\n    targets: ['radius2.example.com:1812']\n",
		refused: targets + "https://example.com\n",
		why:     "is not a domain",
	})
}
