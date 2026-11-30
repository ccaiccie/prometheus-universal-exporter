package exporter

// A collector is found by its name where the fingerprints of its
// configuration are kept (fingerprintGeneration.place, fingerprint.go),
// where the collectors were gone through for every probe, every scrape of a
// static target and every collector the schedule asked about. The tests
// here hold that what is found is what going through them found.
