package mapper

import (
	"path"
	"regexp"
	"strings"

	"github.com/njts/omnidelta/internal/model"
)

type lang int

const (
	langNone lang = iota
	langPython
	langJS
	langGo
)

func langOf(p string) lang {
	base := strings.ToLower(path.Base(p))
	if strings.HasSuffix(base, ".min.js") || strings.HasSuffix(base, ".d.ts") {
		return langNone
	}
	switch path.Ext(base) {
	case ".py":
		return langPython
	case ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte":
		return langJS
	case ".go":
		return langGo
	}
	return langNone
}

// serviceLabels names the hosted services the mapper recognises.
var serviceLabels = map[string]string{
	"stripe": "Stripe", "openai": "OpenAI", "anthropic": "Anthropic", "aws": "AWS", "google-cloud": "Google Cloud",
	"twilio": "Twilio", "sendgrid": "SendGrid", "slack": "Slack", "sentry": "Sentry", "algolia": "Algolia",
	"supabase": "Supabase", "plaid": "Plaid", "pinecone": "Pinecone", "github": "GitHub", "firebase": "Firebase",
	"mailgun": "Mailgun", "postmark": "Postmark", "resend": "Resend", "clerk": "Clerk", "auth0": "Auth0",
	"datadog": "Datadog", "shopify": "Shopify", "mapbox": "Mapbox", "cloudinary": "Cloudinary",
	"segment": "Segment", "mixpanel": "Mixpanel", "intercom": "Intercom", "hubspot": "HubSpot",
	"pusher": "Pusher", "ably": "Ably", "paypal": "PayPal", "square": "Square", "braintree": "Braintree",
	"cohere": "Cohere", "mistral": "Mistral AI", "replicate": "Replicate", "huggingface": "Hugging Face",
}

// sdkImports maps SDK import paths to services. A path also matches the
// modules below it.
var sdkImports = map[lang]map[string]string{
	langPython: {
		"openai": "openai", "anthropic": "anthropic", "stripe": "stripe", "boto3": "aws", "botocore": "aws",
		"google.cloud": "google-cloud", "twilio": "twilio", "sendgrid": "sendgrid", "slack_sdk": "slack",
		"slack_bolt": "slack", "sentry_sdk": "sentry", "algoliasearch": "algolia", "supabase": "supabase",
		"plaid": "plaid", "pinecone": "pinecone", "github": "github", "firebase_admin": "firebase",
		"postmarker": "postmark", "resend": "resend", "auth0": "auth0", "datadog": "datadog", "ddtrace": "datadog",
		"shopify": "shopify", "cloudinary": "cloudinary", "mixpanel": "mixpanel", "hubspot": "hubspot",
		"pusher": "pusher", "ably": "ably", "paypalrestsdk": "paypal", "braintree": "braintree",
		"cohere": "cohere", "mistralai": "mistral", "replicate": "replicate", "huggingface_hub": "huggingface",
	},
	langJS: {
		"openai": "openai", "@anthropic-ai/sdk": "anthropic", "stripe": "stripe", "@stripe/stripe-js": "stripe",
		"@aws-sdk": "aws", "aws-sdk": "aws", "@google-cloud": "google-cloud", "twilio": "twilio",
		"@sendgrid": "sendgrid", "@slack": "slack", "@sentry": "sentry", "algoliasearch": "algolia",
		"@supabase": "supabase", "plaid": "plaid", "@pinecone-database/pinecone": "pinecone", "@octokit": "github",
		"octokit": "github", "firebase": "firebase", "firebase-admin": "firebase", "mailgun.js": "mailgun",
		"postmark": "postmark", "resend": "resend", "@clerk": "clerk", "auth0": "auth0", "@auth0": "auth0",
		"dd-trace": "datadog", "@datadog": "datadog", "@shopify": "shopify", "@mapbox": "mapbox",
		"mapbox-gl": "mapbox", "cloudinary": "cloudinary", "@segment": "segment", "mixpanel": "mixpanel",
		"mixpanel-browser": "mixpanel", "@hubspot": "hubspot", "pusher": "pusher", "pusher-js": "pusher",
		"ably": "ably", "@paypal": "paypal", "square": "square", "braintree": "braintree", "cohere-ai": "cohere",
		"@mistralai/mistralai": "mistral", "replicate": "replicate", "@huggingface": "huggingface",
	},
	langGo: {
		"github.com/stripe/stripe-go": "stripe", "github.com/sashabaranov/go-openai": "openai",
		"github.com/openai/openai-go": "openai", "github.com/anthropics/anthropic-sdk-go": "anthropic",
		"github.com/aws/aws-sdk-go": "aws", "github.com/aws/aws-sdk-go-v2": "aws", "cloud.google.com/go": "google-cloud",
		"github.com/twilio/twilio-go": "twilio", "github.com/sendgrid/sendgrid-go": "sendgrid",
		"github.com/slack-go/slack": "slack", "github.com/getsentry/sentry-go": "sentry",
		"github.com/google/go-github": "github", "firebase.google.com/go": "firebase",
		"github.com/plaid/plaid-go": "plaid", "github.com/pinecone-io/go-pinecone": "pinecone",
		"github.com/DataDog/datadog-go": "datadog", "gopkg.in/DataDog/dd-trace-go.v1": "datadog",
	},
}

// envPrefixes map environment variable prefixes to services.
var envPrefixes = []struct{ prefix, service string }{
	{"STRIPE_", "stripe"}, {"OPENAI_", "openai"}, {"ANTHROPIC_", "anthropic"}, {"AWS_", "aws"},
	{"GOOGLE_CLOUD_", "google-cloud"}, {"GCP_", "google-cloud"}, {"TWILIO_", "twilio"}, {"SENDGRID_", "sendgrid"},
	{"SLACK_", "slack"}, {"SENTRY_", "sentry"}, {"ALGOLIA_", "algolia"}, {"SUPABASE_", "supabase"},
	{"PLAID_", "plaid"}, {"PINECONE_", "pinecone"}, {"GITHUB_", "github"}, {"FIREBASE_", "firebase"},
	{"MAILGUN_", "mailgun"}, {"POSTMARK_", "postmark"}, {"RESEND_", "resend"}, {"CLERK_", "clerk"},
	{"AUTH0_", "auth0"}, {"DATADOG_", "datadog"}, {"DD_", "datadog"}, {"SHOPIFY_", "shopify"},
	{"MAPBOX_", "mapbox"}, {"CLOUDINARY_", "cloudinary"}, {"SEGMENT_", "segment"}, {"MIXPANEL_", "mixpanel"},
	{"INTERCOM_", "intercom"}, {"HUBSPOT_", "hubspot"}, {"PUSHER_", "pusher"}, {"ABLY_", "ably"},
	{"PAYPAL_", "paypal"}, {"SQUARE_", "square"}, {"BRAINTREE_", "braintree"}, {"COHERE_", "cohere"},
	{"MISTRAL_", "mistral"}, {"REPLICATE_", "replicate"}, {"HF_", "huggingface"}, {"HUGGINGFACE_", "huggingface"},
}

// publicEnvPrefixes are added by frameworks to expose a variable to the
// browser; they are dropped before matching.
var publicEnvPrefixes = []string{"NEXT_PUBLIC_", "NUXT_PUBLIC_", "VITE_", "REACT_APP_", "EXPO_PUBLIC_", "PUBLIC_"}

var (
	pyImportRE   = regexp.MustCompile(`^\s*import\s+(.+)$`)
	pyFromRE     = regexp.MustCompile(`^\s*from\s+([A-Za-z_][\w.]*)\s+import\b`)
	jsImportRE   = regexp.MustCompile("(?:\\bfrom\\s*|\\brequire\\s*\\(\\s*|\\bimport\\s*\\(\\s*|^\\s*import\\s+)[\"'`]([^\"'`]+)[\"'`]")
	goImportRE   = regexp.MustCompile(`^\s*import\s+(?:[\w.]+\s+)?"([^"]+)"`)
	goBlockRE    = regexp.MustCompile(`^\s*(?:[\w.]+\s+)?"([^"]+)"`)
	envTemplRE   = regexp.MustCompile(`^\s*(?:export\s+)?([A-Z][A-Z0-9_]*)\s*=`)
	apiVersionRE = regexp.MustCompile(`(?i)\bapi_?version\b["']?\s*[:=]\s*["'](\d{4}-\d{2}-\d{2}(?:\.[a-z]+)?)["']`)
	// unknownEnvRE matches variables that look like the address or key of an
	// external service: SUPPLIER_API_URL, but not API_URL or PORT.
	unknownEnvRE = regexp.MustCompile(`^[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)*_(?:API_KEY|API_TOKEN|API_URL|API_BASE|API_HOST|API_SECRET|SECRET_KEY|ACCESS_TOKEN|ACCESS_KEY|AUTH_TOKEN|CLIENT_ID|CLIENT_SECRET|WEBHOOK_SECRET|DSN)$`)
)

var envRefRE = map[lang]*regexp.Regexp{
	langPython: regexp.MustCompile(`os\.(?:environ(?:\.get)?\s*[\[(]|getenv\s*\()\s*["']([A-Z][A-Z0-9_]*)["']`),
	langJS:     regexp.MustCompile("(?:process\\.env|import\\.meta\\.env)(?:\\.([A-Z][A-Z0-9_]*)|\\[\\s*[\"'`]([A-Z][A-Z0-9_]*)[\"'`]\\s*\\])"),
	langGo:     regexp.MustCompile(`os\.(?:Getenv|LookupEnv)\(\s*"([A-Z][A-Z0-9_]*)"`),
}

// isEnvTemplate reports whether a file documents environment variables
// without holding their values. A .env file itself is never read.
func isEnvTemplate(base string) bool {
	switch base {
	case "example.env", "sample.env", "env.example", "env.sample", ".env.example", ".env.sample", ".env.template", ".env.dist", ".env.defaults":
		return true
	}
	if !strings.HasPrefix(base, ".env.") {
		return false
	}
	for _, s := range []string{".example", ".sample", ".template", ".dist"} {
		if strings.HasSuffix(base, s) {
			return true
		}
	}
	return false
}

// importsOf returns the modules a line of source imports. goBlock carries
// whether a Go import block is open.
func importsOf(l lang, line string, goBlock *bool) []string {
	switch l {
	case langPython:
		if mm := pyFromRE.FindStringSubmatch(line); mm != nil {
			return []string{mm[1]}
		}
		if mm := pyImportRE.FindStringSubmatch(line); mm != nil {
			var out []string
			for _, part := range strings.Split(mm[1], ",") {
				mod, _, _ := strings.Cut(strings.TrimSpace(part), " ")
				if mod != "" {
					out = append(out, mod)
				}
			}
			return out
		}
	case langJS:
		var out []string
		for _, mm := range jsImportRE.FindAllStringSubmatch(line, -1) {
			out = append(out, mm[1])
		}
		return out
	case langGo:
		trimmed := strings.TrimSpace(line)
		switch {
		case *goBlock:
			if trimmed == ")" {
				*goBlock = false
			} else if mm := goBlockRE.FindStringSubmatch(line); mm != nil {
				return []string{mm[1]}
			}
		case trimmed == "import (":
			*goBlock = true
		default:
			if mm := goImportRE.FindStringSubmatch(line); mm != nil {
				return []string{mm[1]}
			}
		}
	}
	return nil
}

// sdkService returns the service whose SDK mod is, or "".
func sdkService(l lang, mod string) string {
	sep := "/"
	if l == langPython {
		sep = "."
	}
	for {
		if svc, ok := sdkImports[l][mod]; ok {
			return svc
		}
		i := strings.LastIndex(mod, sep)
		if i < 0 {
			return ""
		}
		mod = mod[:i]
	}
}

// envService returns the service an environment variable belongs to, or "".
func envService(name string) string {
	for _, p := range publicEnvPrefixes {
		name = strings.TrimPrefix(name, p)
	}
	for _, e := range envPrefixes {
		if strings.HasPrefix(name, e.prefix) {
			return e.service
		}
	}
	return ""
}

// serviceHits is what points at one service.
type serviceHits struct {
	version   string
	versionEv []model.Evidence
	imports   []model.Evidence
	env       []model.Evidence
	files     []string
}

// services finds the hosted services the code calls: from SDK imports, from
// the environment variables it reads, and from env templates. A variable
// that looks like an external service's key or address but matches no known
// service is listed on its own, so you can decide.
func (m *mapping) services(sources, envFiles []string) {
	known := map[string]*serviceHits{}
	unknown := map[string]*serviceHits{}
	hits := func(set map[string]*serviceHits, key, file string) *serviceHits {
		h := set[key]
		if h == nil {
			h = &serviceHits{}
			set[key] = h
		}
		h.files = append(h.files, file)
		return h
	}
	env := func(name, file string, ev model.Evidence) {
		if svc := envService(name); svc != "" {
			h := hits(known, svc, file)
			h.env = append(h.env, ev)
		} else if unknownEnvRE.MatchString(name) {
			h := hits(unknown, name, file)
			h.env = append(h.env, ev)
		}
	}

	for _, p := range sources {
		if m.sourceRead >= m.lim.MaxSource {
			m.truncated = true
			break
		}
		l := langOf(p)
		f := m.read(p, m.lim.MaxFileSize, false)
		if f == nil {
			continue
		}
		m.sourceRead += int64(len(f.data))
		goBlock := false
		stripe := false
		for i, line := range f.lines {
			for _, mod := range importsOf(l, line, &goBlock) {
				if svc := sdkService(l, mod); svc != "" {
					h := hits(known, svc, p)
					h.imports = append(h.imports, f.ev(i+1, mod))
					stripe = stripe || svc == "stripe"
				}
			}
			for _, mm := range envRefRE[l].FindAllStringSubmatch(line, -1) {
				name := mm[1]
				if name == "" && len(mm) > 2 {
					name = mm[2]
				}
				env(name, p, f.ev(i+1, name))
			}
		}
		// Stripe pins its API version in code; that version is what its
		// changelog entries apply to.
		if stripe {
			for i, line := range f.lines {
				if mm := apiVersionRE.FindStringSubmatch(line); mm != nil {
					h := known["stripe"]
					if h.version == "" {
						h.version = mm[1]
					}
					h.versionEv = append(h.versionEv, f.ev(i+1, mm[1]))
				}
			}
		}
	}
	for _, p := range envFiles {
		f := m.read(p, m.lim.MaxFileSize, false)
		if f == nil {
			continue
		}
		for i, line := range f.lines {
			if mm := envTemplRE.FindStringSubmatch(line); mm != nil {
				env(mm[1], p, f.ev(i+1, mm[1]))
			}
		}
	}

	for _, svc := range sortedKeys(known) {
		h := known[svc]
		ev := append(append(append([]model.Evidence{}, h.versionEv...), h.imports...), h.env...)
		m.add(model.StackItem{Kind: model.ItemKindService, Ecosystem: "service", Name: svc, Label: serviceLabels[svc],
			Version: h.version, Direct: true, Dev: allTests(h.files), Evidence: ev})
	}
	for _, name := range sortedKeys(unknown) {
		h := unknown[name]
		m.add(model.StackItem{Kind: model.ItemKindService, Ecosystem: "env", Name: name, Direct: true,
			Dev: allTests(h.files), Evidence: h.env})
	}
}

func allTests(files []string) bool {
	if len(files) == 0 {
		return false
	}
	for _, f := range files {
		if !isTestPath(f) {
			return false
		}
	}
	return true
}
