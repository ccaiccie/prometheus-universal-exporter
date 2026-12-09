package exporter

import (
	"fmt"
	"net/http"
	"strings"
)

// Once the exporter's Basic Auth credential has been typed in, a browser
// attaches it to every request to the exporter, including those a page of
// another site makes: a link, an image, a form or a redirect there is
// enough. So such a page could make a logged-in browser:
//   - probe a target of its choosing through a collector that holds a
//     credential, sending the credential to it (unless the collector's
//     target policy keeps it to its own targets);
//   - reload the configuration with a form posted to /-/reload;
//   - open the debug page on a target of its choosing.
//
// Without Basic Auth the same page could still reach an exporter on the
// visitor's own network, at localhost or on an intranet, which the page's
// own site cannot.
//
// A browser states where each request comes from in Sec-Fetch-Site. The
// exporter's own pages are same-origin, and a typed address or a bookmark is
// none. Every other page is cross-site, or same-site for another port or
// subdomain of the same site, which belongs to the exporter no more than
// another site does. Every endpoint except /health and /ready refuses those
// last two. Prometheus, curl and every other non-browser client send no
// Sec-Fetch-Site and are let through, as are the exporter's own pages. A
// page cannot set or remove the header (a forbidden header name), so its
// value comes from the browser.
//
// One kind of request from another page is let through: a click on a link
// to one of the pages that only show what the exporter has (browsable),
// such as the Target Allocator's links to its replicas' static targets. The
// browser sends it as a top-level navigation, a GET whose Sec-Fetch-Mode is
// navigate and whose Sec-Fetch-Dest is document. The page it opens is the
// visitor's own tab, which the other site can neither read nor frame, and
// opening it does nothing: no probe, no debug run, no scrape, no reload. A
// GET of the same page that is no navigation (a script's fetch, an image,
// an iframe) is still refused, as is a navigation to anything that acts.
//
// A browser too old to send Sec-Fetch-Site is let through. Its Origin is not
// compared with the request's own host, because a reverse proxy in front of
// the exporter may rewrite the Host, and the comparison would then refuse
// the exporter's own pages behind it.

// crossSiteSources are the values of Sec-Fetch-Site that a page other than
// the exporter's own sent.
var crossSiteSources = map[string]bool{"cross-site": true, "same-site": true}

// sameOriginOnly refuses, with 403, a request the browser says a page of
// another site or of another origin of the same site made, before next sees
// it or its credential is checked.
func sameOriginOnly(next http.HandlerFunc) http.HandlerFunc {
	return sameOriginOr(nil, next)
}

// sameOriginOr is sameOriginOnly that lets through, too, a click from
// another page on a link to a page that only shows (browsable): a top-level
// navigation that browsable says opens such a page. browsable nil lets none
// through.
func sameOriginOr(browsable func(*http.Request) bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		site := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
		opened := browsable != nil && topLevelNavigation(r) && browsable(r)
		if crossSiteSources[site] && !opened {
			http.Error(w, fmt.Sprintf("the browser says this request comes from a page of another site (Sec-Fetch-Site: %s); the exporter answers its own pages and clients that are not browsers only, and a link from another page to a page that only shows what it has. Open the address directly instead", site), http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// topLevelNavigation says r is the browser opening a page in a tab or a
// window: a GET whose Sec-Fetch-Mode is navigate and whose Sec-Fetch-Dest
// is document, not an iframe, an image or a script's fetch.
func topLevelNavigation(r *http.Request) bool {
	return r.Method == http.MethodGet &&
		strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Mode")), "navigate") &&
		strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")), "document")
}

// anyRequest is browsable for a page that only shows whatever it is asked.
func anyRequest(*http.Request) bool { return true }

// withoutDebug is browsable for the static targets endpoint: what it serves,
// not ?debug=<name>, which scrapes a target.
func withoutDebug(r *http.Request) bool {
	_, debug := r.URL.Query()[probeDebugParam]
	return !debug
}
