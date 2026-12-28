package main

import (
	"errors"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

var errInvalidHostname = errors.New("enter a valid hostname, e.g. app.example.com")

// Hyphen placement is checked in parseHostname: idna's own check also rejects
// "--" in positions 3-4, which real hostnames such as r3---sn.example.com use.
var hostnameProfile = idna.New(
	idna.MapForLookup(),
	idna.BidiRule(),
	idna.CheckHyphens(false),
	idna.StrictDomainName(true),
	idna.VerifyDNSLength(true),
)

// parseHostname returns the normalized (lowercase, punycode, no trailing dot)
// hostname and its registrable root domain.
func parseHostname(input string) (hostname, rootDomain string, err error) {
	input = strings.TrimSuffix(strings.TrimSpace(input), ".")
	hostname, err = hostnameProfile.ToASCII(input)
	if err != nil {
		return "", "", errInvalidHostname
	}

	labels := strings.Split(hostname, ".")
	for _, label := range labels {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", "", errInvalidHostname
		}
	}
	// No TLD is numeric, so this rejects IPv4 addresses.
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", "", errInvalidHostname
	}

	// Private suffixes (github.io, vercel.app) are real sites, unlike co.uk.
	suffix, icann := publicsuffix.PublicSuffix(hostname)
	if hostname == suffix && !icann && len(labels) > 1 {
		return hostname, hostname, nil
	}

	rootDomain, err = publicsuffix.EffectiveTLDPlusOne(hostname)
	if err != nil {
		return "", "", errInvalidHostname
	}
	return hostname, rootDomain, nil
}
