package mailserver

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"
)

// DNSResolver abstracts DNS lookups so unit tests can inject deterministic records.
type DNSResolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

type netDNSResolver struct {
	r *net.Resolver
}

func DefaultDNSResolver() DNSResolver {
	return &netDNSResolver{r: net.DefaultResolver}
}

func (n *netDNSResolver) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	return n.r.LookupMX(ctx, name)
}

func (n *netDNSResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	return n.r.LookupTXT(ctx, name)
}

type DomainDNSInput struct {
	Domain         string
	PublicHostname string
	PublicIPv4     string
	PublicIPv6     string
	DKIMSelector   string
	DKIMAlgorithm  string
	DKIMPublicKey  string
	VerifyToken    string
}

// BuildExpectedDNSRecords constructs the 5 required DNS records in unchecked state.
func BuildExpectedDNSRecords(in DomainDNSInput) []DNSRecord {
	spfTokens := []string{"v=spf1", "mx"}
	if ip4 := strings.TrimSpace(in.PublicIPv4); ip4 != "" {
		spfTokens = append(spfTokens, "ip4:"+ip4)
	}
	if ip6 := strings.TrimSpace(in.PublicIPv6); ip6 != "" {
		spfTokens = append(spfTokens, "ip6:"+ip6)
	}
	spfTokens = append(spfTokens, "~all")

	dkimKeyType := "ed25519"
	if in.DKIMAlgorithm == "rsa2048" {
		dkimKeyType = "rsa"
	}
	dkimExpected := fmt.Sprintf("v=DKIM1; k=%s; p=%s", dkimKeyType, in.DKIMPublicKey)

	return []DNSRecord{
		{
			Purpose:  "ownership",
			Name:     "_bryfo-verify." + in.Domain,
			Type:     "TXT",
			Expected: "bryfo-site-verification=" + in.VerifyToken,
			Found:    []string{},
			Status:   "unchecked",
		},
		{
			Purpose:  "mx",
			Name:     in.Domain,
			Type:     "MX",
			Expected: fmt.Sprintf("10 %s.", strings.TrimSuffix(in.PublicHostname, ".")),
			Found:    []string{},
			Status:   "unchecked",
		},
		{
			Purpose:  "spf",
			Name:     in.Domain,
			Type:     "TXT",
			Expected: strings.Join(spfTokens, " "),
			Found:    []string{},
			Status:   "unchecked",
		},
		{
			Purpose:  "dkim",
			Name:     fmt.Sprintf("%s._domainkey.%s", in.DKIMSelector, in.Domain),
			Type:     "TXT",
			Expected: dkimExpected,
			Found:    []string{},
			Status:   "unchecked",
		},
		{
			Purpose:  "dmarc",
			Name:     "_dmarc." + in.Domain,
			Type:     "TXT",
			Expected: fmt.Sprintf("v=DMARC1; p=quarantine; rua=mailto:postmaster@%s", in.Domain),
			Found:    []string{},
			Status:   "unchecked",
		},
	}
}

// VerifyDomainDNS runs live MX/TXT checks for ownership, MX, single valid SPF, DKIM (rejoining segmented TXT), and single valid DMARC.
func VerifyDomainDNS(ctx context.Context, resolver DNSResolver, in DomainDNSInput) ([]DNSRecord, bool) {
	if resolver == nil {
		resolver = DefaultDNSResolver()
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	records := BuildExpectedDNSRecords(in)
	allPass := true

	for i := range records {
		rec := &records[i]
		switch rec.Purpose {
		case "ownership":
			txts, err := resolver.LookupTXT(lookupCtx, rec.Name)
			if err != nil {
				rec.Status = classifyDNSError(err)
				allPass = false
				continue
			}
			rec.Found = nonNilStrings(txts)
			matched := false
			for _, t := range txts {
				if strings.TrimSpace(t) == rec.Expected {
					matched = true
					break
				}
			}
			if matched {
				rec.Status = "pass"
			} else if len(txts) == 0 {
				rec.Status = "missing"
				allPass = false
			} else {
				rec.Status = "mismatch"
				allPass = false
			}

		case "mx":
			mxs, err := resolver.LookupMX(lookupCtx, rec.Name)
			if err != nil {
				rec.Status = classifyDNSError(err)
				allPass = false
				continue
			}
			targetHost := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.PublicHostname), "."))
			found := make([]string, 0, len(mxs))
			matched := false
			for _, mx := range mxs {
				h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(mx.Host), "."))
				found = append(found, fmt.Sprintf("%d %s.", mx.Pref, h))
				if h == targetHost {
					matched = true
				}
			}
			rec.Found = found
			if matched {
				rec.Status = "pass"
			} else if len(found) == 0 {
				rec.Status = "missing"
				allPass = false
			} else {
				rec.Status = "mismatch"
				allPass = false
			}

		case "spf":
			txts, err := resolver.LookupTXT(lookupCtx, rec.Name)
			if err != nil {
				rec.Status = classifyDNSError(err)
				allPass = false
				continue
			}
			spfRecords := make([]string, 0)
			for _, t := range txts {
				norm := strings.TrimSpace(t)
				if strings.HasPrefix(strings.ToLower(norm), "v=spf1 ") || strings.EqualFold(norm, "v=spf1") {
					spfRecords = append(spfRecords, norm)
				}
			}
			rec.Found = spfRecords
			if len(spfRecords) == 0 {
				rec.Status = "missing"
				allPass = false
			} else if len(spfRecords) > 1 {
				// RFC 7208 §3.2: multiple SPF TXT records cause PermError.
				rec.Status = "mismatch"
				allPass = false
			} else if spfMatchesOutbound(spfRecords[0], in.PublicIPv4, in.PublicIPv6) {
				rec.Status = "pass"
			} else {
				rec.Status = "mismatch"
				allPass = false
			}

		case "dkim":
			txts, err := resolver.LookupTXT(lookupCtx, rec.Name)
			if err != nil {
				rec.Status = classifyDNSError(err)
				allPass = false
				continue
			}
			rec.Found = nonNilStrings(txts)
			if len(txts) == 0 {
				rec.Status = "missing"
				allPass = false
				continue
			}
			if dkimMatches(txts, in.DKIMAlgorithm, in.DKIMPublicKey) {
				rec.Status = "pass"
			} else {
				rec.Status = "mismatch"
				allPass = false
			}

		case "dmarc":
			txts, err := resolver.LookupTXT(lookupCtx, rec.Name)
			if err != nil {
				rec.Status = classifyDNSError(err)
				allPass = false
				continue
			}
			dmarcs := make([]string, 0)
			for _, t := range txts {
				norm := strings.TrimSpace(t)
				if strings.HasPrefix(strings.ToUpper(norm), "V=DMARC1;") {
					dmarcs = append(dmarcs, norm)
				}
			}
			rec.Found = dmarcs
			if len(dmarcs) == 0 {
				rec.Status = "missing"
				allPass = false
			} else if len(dmarcs) > 1 {
				rec.Status = "mismatch"
				allPass = false
			} else if dmarcHasValidPolicy(dmarcs[0]) {
				rec.Status = "pass"
			} else {
				rec.Status = "mismatch"
				allPass = false
			}
		}
	}

	return records, allPass
}

func classifyDNSError(err error) string {
	var dnsErr *net.DNSError
	if err != nil && (isNotFoundErr(err) || (asDNSError(err, &dnsErr) && dnsErr.IsNotFound)) {
		return "missing"
	}
	return "error"
}

func asDNSError(err error, target **net.DNSError) bool {
	de, ok := err.(*net.DNSError)
	if ok {
		*target = de
	}
	return ok
}

func isNotFoundErr(err error) bool {
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "no such host") || strings.Contains(lower, "nxdomain")
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func spfMatchesOutbound(record, ipv4, ipv6 string) bool {
	tokens := strings.Fields(strings.ToLower(record))
	if len(tokens) == 0 || tokens[0] != "v=spf1" {
		return false
	}
	hasAll := false
	hasMX := false
	hasIP4 := false
	hasIP6 := false
	wantIP4 := strings.ToLower(strings.TrimSpace(ipv4))
	wantIP6 := strings.ToLower(strings.TrimSpace(ipv6))

	for _, tok := range tokens[1:] {
		// Reject overly permissive +all / bare all.
		if tok == "all" || tok == "+all" {
			return false
		}
		// RFC 7208 evaluates mechanisms strictly left-to-right: anything after all is unreachable.
		if tok == "-all" || tok == "~all" || tok == "?all" {
			hasAll = true
			break
		}
		// Only Pass mechanisms (no qualifier or '+' qualifier) authorize outbound sending.
		if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "~") || strings.HasPrefix(tok, "?") {
			continue
		}
		mech := strings.TrimPrefix(tok, "+")
		if mech == "mx" || strings.HasPrefix(mech, "mx:") || strings.HasPrefix(mech, "mx/") {
			hasMX = true
		}
		if wantIP4 != "" && (mech == "ip4:"+wantIP4 || strings.HasPrefix(mech, "ip4:"+wantIP4+"/")) {
			hasIP4 = true
		}
		if wantIP6 != "" && (mech == "ip6:"+wantIP6 || strings.HasPrefix(mech, "ip6:"+wantIP6+"/")) {
			hasIP6 = true
		}
	}
	if !hasAll {
		return false
	}
	if wantIP4 != "" && !hasMX && !hasIP4 {
		return false
	}
	if wantIP6 != "" && !hasMX && !hasIP6 {
		return false
	}
	return hasMX || hasIP4 || hasIP6
}

func dkimMatches(txts []string, algorithm, expectedPubKey string) bool {
	wantK := "ed25519"
	if algorithm == "rsa2048" {
		wantK = "rsa"
	}
	expectedNoSpace := strings.Join(strings.Fields(expectedPubKey), "")
	if expectedNoSpace == "" {
		return false
	}
	candidates := append([]string{}, txts...)
	if len(txts) > 1 {
		// Also test concatenated chunks in case an upstream resolver returned unjoined segments.
		candidates = append(candidates, strings.Join(txts, ""))
	}
	for _, raw := range candidates {
		// Strip accidental embedded quotes and whitespace inside p= value.
		cleaned := strings.ReplaceAll(raw, "\"", "")
		tags := map[string]string{}
		duplicateTag := false
		for _, part := range strings.Split(cleaned, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			k, v, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(k))
			if _, exists := tags[key]; exists {
				duplicateTag = true
				break
			}
			tags[key] = strings.TrimSpace(v)
		}
		if duplicateTag {
			continue
		}
		if tags["v"] != "" && !strings.EqualFold(tags["v"], "DKIM1") {
			continue
		}
		kVal := strings.ToLower(tags["k"])
		if kVal == "" {
			kVal = "rsa" // RFC 6376 default
		}
		if kVal != wantK {
			continue
		}
		pVal, hasPTag := tags["p"]
		if !hasPTag {
			continue
		}
		// RFC 6376 §3.6.1: an empty p= value explicitly indicates a revoked DKIM key and must never pass.
		pubNoSpace := strings.Join(strings.Fields(pVal), "")
		if pubNoSpace == "" {
			continue
		}
		if pubNoSpace == expectedNoSpace {
			return true
		}
	}
	return false
}

func dmarcHasValidPolicy(record string) bool {
	for _, part := range strings.Split(record, ";") {
		part = strings.TrimSpace(part)
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "p") {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "none", "quarantine", "reject":
				return true
			}
		}
	}
	return false
}
