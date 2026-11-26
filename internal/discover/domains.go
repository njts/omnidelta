package discover

import (
	"net/url"
	"strings"

	"github.com/njts/omnidelta/internal/model"
)

// vendorDomains are the domains each hosted service publishes its own
// documentation on. A page a web search found is watched only on one of
// them: anyone can publish a page that looks like a vendor's changelog.
var vendorDomains = map[string][]string{
	"service:stripe":       {"stripe.com"},
	"service:openai":       {"openai.com"},
	"service:anthropic":    {"anthropic.com", "claude.com"},
	"service:aws":          {"aws.amazon.com", "docs.aws.amazon.com"},
	"service:google-cloud": {"cloud.google.com"},
	"service:twilio":       {"twilio.com"},
	"service:sendgrid":     {"sendgrid.com", "twilio.com"},
	"service:slack":        {"slack.com"},
	"service:sentry":       {"sentry.io"},
	"service:algolia":      {"algolia.com"},
	"service:supabase":     {"supabase.com"},
	"service:plaid":        {"plaid.com"},
	"service:pinecone":     {"pinecone.io"},
	"service:github":       {"github.blog", "docs.github.com"},
	"service:firebase":     {"firebase.google.com"},
	"service:mailgun":      {"mailgun.com"},
	"service:postmark":     {"postmarkapp.com"},
	"service:resend":       {"resend.com"},
	"service:clerk":        {"clerk.com"},
	"service:auth0":        {"auth0.com"},
	"service:datadog":      {"datadoghq.com"},
	"service:shopify":      {"shopify.dev", "shopify.com"},
	"service:mapbox":       {"mapbox.com"},
	"service:cloudinary":   {"cloudinary.com"},
	"service:segment":      {"segment.com"},
	"service:mixpanel":     {"mixpanel.com"},
	"service:intercom":     {"intercom.com"},
	"service:hubspot":      {"hubspot.com"},
	"service:pusher":       {"pusher.com"},
	"service:ably":         {"ably.com"},
	"service:paypal":       {"paypal.com"},
	"service:square":       {"squareup.com"},
	"service:braintree":    {"braintreepayments.com", "developer.paypal.com"},
	"service:cohere":       {"cohere.com"},
	"service:mistral":      {"mistral.ai"},
	"service:replicate":    {"replicate.com"},
	"service:huggingface":  {"huggingface.co"},
}

// codeHosts serve many owners' pages: a link to one ties only that repo's
// pages to a dependency, not the whole host.
var codeHosts = map[string]bool{"github.com": true, "gitlab.com": true, "bitbucket.org": true}

// boundPlaces are where the code ties a dependency's pages to it: its
// vendor's domains, and the places its registry links point to (a host, or
// a repo on a code host).
func boundPlaces(it model.StackItem, links map[string]string) []string {
	places := append([]string(nil), vendorDomains[it.DepKey()]...)
	for _, l := range links {
		u, err := url.Parse(l)
		if err != nil || u.Hostname() == "" {
			continue
		}
		host := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
		if codeHosts[host] {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
				continue
			}
			places = append(places, host+"/"+strings.ToLower(parts[0])+"/"+strings.ToLower(strings.TrimSuffix(parts[1], ".git")))
			continue
		}
		places = append(places, host)
	}
	return places
}

// inPlace reports whether raw is an https page at one of places: on a
// domain or below it, or within a repo's path on a code host.
func inPlace(raw string, places []string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	page := strings.TrimPrefix(host, "www.") + strings.ToLower(u.Path)
	for _, p := range places {
		if strings.Contains(p, "/") {
			if page == p || strings.HasPrefix(page, p+"/") {
				return true
			}
			continue
		}
		if host == p || strings.HasSuffix(host, "."+p) {
			return true
		}
	}
	return false
}
