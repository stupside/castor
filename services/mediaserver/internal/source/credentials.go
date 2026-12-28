package source

import (
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// credentials are the captured headers that prove who is asking.
var credentials = []string{"Cookie", "Authorization", "Proxy-Authorization"}

// HeadersFor is h, captured for home, as a request to u may carry it: a manifest may name any host, and credentials stay on home's site.
func HeadersFor(home, u *url.URL, h http.Header) http.Header {
	if sameSite(home, u) ||
		!slices.ContainsFunc(credentials, func(name string) bool { return len(h.Values(name)) > 0 }) {
		return h
	}
	out := h.Clone()
	for _, name := range credentials {
		out.Del(name)
	}
	return out
}

// sameSite is two hosts under one registrable domain, or the same host where there is none.
func sameSite(a, b *url.URL) bool {
	hostA, hostB := strings.ToLower(a.Hostname()), strings.ToLower(b.Hostname())
	if hostA == hostB {
		return true
	}
	// An address has no domain, though the list would read its last numbers as one.
	if _, err := netip.ParseAddr(hostA); err == nil {
		return false
	}
	siteA, errA := publicsuffix.EffectiveTLDPlusOne(hostA)
	siteB, errB := publicsuffix.EffectiveTLDPlusOne(hostB)
	return errA == nil && errB == nil && siteA == siteB
}
