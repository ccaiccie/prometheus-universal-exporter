package kafka

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/kafkatest"
)

// A broker reads as the newest release whose markers, and every older
// release's, the versions it speaks reach: one that speaks each release's
// markers up to a release reads as that one, one a marker short of it as
// the one before, and one that reaches none of 2.2's as 2.1.
func TestABrokersReleaseIsTheNewestWhoseRequestsItSpeaks(t *testing.T) {
	upTo := func(name string) map[int16][2]int16 {
		spoken := map[int16][2]int16{}
		for _, release := range kafkaReleases {
			for _, m := range release.markers {
				if versions, ok := spoken[m.key]; !ok || versions[1] < m.version {
					spoken[m.key] = [2]int16{0, m.version}
				}
			}
			if release.name == name {
				return spoken
			}
		}
		t.Fatalf("no release %s", name)
		return nil
	}
	for i, release := range kafkaReleases {
		spoken := upTo(release.name)
		if got := kafkaVersionAtLeast(spoken); got != release.name {
			t.Errorf("a broker of %s's requests reads as %s", release.name, got)
		}
		// One marker of the release short of its version.
		m := release.markers[0]
		spoken[m.key] = [2]int16{0, m.version - 1}
		want := "2.1"
		if i > 0 {
			want = kafkaReleases[i-1].name
		}
		if got := kafkaVersionAtLeast(spoken); got != want {
			t.Errorf("a broker of %s's requests but %d at v%d reads as %s, want %s", release.name, m.key, m.version-1, got, want)
		}
	}
	if got := kafkaVersionAtLeast(map[int16][2]int16{kafkaKeyMetadata: {0, 7}}); got != "2.1" {
		t.Errorf("a broker of 2.1's requests reads as %s", got)
	}
}

// The document says the release of the broker the scrape asked first, as
// the versions it lists in its answer to ApiVersions read: the stand-in's
// own, which reach none of 2.2's markers, read as 2.1, and those of a
// broker of 3.9 as 3.9.
func TestAKafkaScrapeSaysTheBrokersRelease(t *testing.T) {
	k := kafkaCluster3(t, false)
	doc, err := kafkaDoc(t, kafkaCollector(t, nil), k.Brokers[0].Addr)
	if err != nil {
		t.Fatal(err)
	}
	if doc.VersionAtLeast != "2.1" {
		t.Errorf("the stand-in reads as %q, want 2.1", doc.VersionAtLeast)
	}
	k.Edit(func(c *kafkatest.Cluster) {
		c.Versions = map[int16][2]int16{}
		for _, release := range kafkaReleases {
			for _, m := range release.markers {
				if v, ok := c.Versions[m.key]; (!ok || v[1] < m.version) && release.name <= "3.9" {
					c.Versions[m.key] = [2]int16{0, m.version}
				}
			}
		}
		// What the scrape sends it must still speak.
		for _, api := range kafkaAPIs {
			if v := c.Versions[api.key]; v[1] < api.version {
				c.Versions[api.key] = [2]int16{0, api.version}
			}
		}
	})
	if doc, err = kafkaDoc(t, kafkaCollector(t, nil), k.Brokers[0].Addr); err != nil {
		t.Fatal(err)
	}
	if doc.VersionAtLeast != "3.9" {
		t.Errorf("a broker of 3.9's versions reads as %q", doc.VersionAtLeast)
	}
}
