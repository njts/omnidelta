package discover

import "github.com/njts/omnidelta/internal/model"

type knownSource struct{ url, kind, title string }

// known lists official pages for dependencies whose registries say nothing
// useful: runtimes, hosted services and platforms. Keys are dependency keys.
// The decider still judges each one.
var known = map[string][]knownSource{
	"runtime:python":     {{"https://www.python.org/downloads/", "page", "Python releases and their status"}},
	"runtime:nodejs":     {{"https://nodejs.org/en/about/previous-releases", "page", "Node.js release schedule"}},
	"runtime:go":         {{"https://go.dev/doc/devel/release", "page", "Go release history"}},
	"runtime:ruby":       {{"https://www.ruby-lang.org/en/downloads/branches/", "page", "Ruby maintenance branches"}},
	"runtime:php":        {{"https://www.php.net/supported-versions.php", "page", "PHP supported versions"}},
	"runtime:aws-lambda": {{"https://docs.aws.amazon.com/lambda/latest/dg/lambda-runtimes.html", "page", "AWS Lambda runtimes"}},

	"service:stripe": {
		{"https://docs.stripe.com/upgrades", "page", "Stripe API upgrades"},
		{"https://docs.stripe.com/changelog", "page", "Stripe changelog"},
	},
	"service:openai": {
		{"https://platform.openai.com/docs/deprecations", "page", "OpenAI deprecations"},
		{"https://platform.openai.com/docs/changelog", "page", "OpenAI API changelog"},
	},
	"service:anthropic": {
		{"https://docs.anthropic.com/en/release-notes/api", "page", "Anthropic API release notes"},
		{"https://docs.anthropic.com/en/docs/about-claude/model-deprecations", "page", "Anthropic model deprecations"},
	},
	"service:twilio":      {{"https://www.twilio.com/en-us/changelog", "page", "Twilio changelog"}},
	"service:slack":       {{"https://api.slack.com/changelog", "page", "Slack platform changelog"}},
	"service:github":      {{"https://github.blog/changelog/", "page", "GitHub Changelog"}},
	"service:sentry":      {{"https://sentry.io/changelog/", "page", "Sentry changelog"}},
	"service:supabase":    {{"https://supabase.com/changelog", "page", "Supabase changelog"}},
	"service:plaid":       {{"https://plaid.com/docs/changelog/", "page", "Plaid changelog"}},
	"service:pinecone":    {{"https://docs.pinecone.io/release-notes", "page", "Pinecone release notes"}},
	"service:clerk":       {{"https://clerk.com/changelog", "page", "Clerk changelog"}},
	"service:auth0":       {{"https://auth0.com/changelog", "page", "Auth0 changelog"}},
	"service:shopify":     {{"https://shopify.dev/changelog", "page", "Shopify developer changelog"}},
	"service:hubspot":     {{"https://developers.hubspot.com/changelog", "page", "HubSpot developer changelog"}},
	"service:cohere":      {{"https://docs.cohere.com/changelog", "page", "Cohere changelog"}},
	"service:mistral":     {{"https://docs.mistral.ai/getting-started/changelog/", "page", "Mistral AI changelog"}},
	"service:replicate":   {{"https://replicate.com/changelog", "page", "Replicate changelog"}},
	"service:huggingface": {{"https://huggingface.co/changelog", "page", "Hugging Face changelog"}},
	"service:firebase":    {{"https://firebase.google.com/support/releases", "page", "Firebase release notes"}},

	"platform:fly": {
		{"https://fly.io/changelog/", "page", "Fly.io changelog"},
		{"https://community.fly.io/c/fresh-produce/", "page", "Fly.io Fresh Produce"},
		{"https://fly.io/docs/about/pricing/", "page", "Fly.io pricing"},
	},
	"platform:vercel":             {{"https://vercel.com/changelog", "page", "Vercel changelog"}},
	"platform:netlify":            {{"https://www.netlify.com/changelog/", "page", "Netlify changelog"}},
	"platform:render":             {{"https://render.com/changelog", "page", "Render changelog"}},
	"platform:railway":            {{"https://railway.com/changelog", "page", "Railway changelog"}},
	"platform:heroku":             {{"https://devcenter.heroku.com/changelog", "page", "Heroku changelog"}},
	"platform:cloudflare-workers": {{"https://developers.cloudflare.com/workers/platform/changelog/", "page", "Cloudflare Workers changelog"}},
	"platform:firebase":           {{"https://firebase.google.com/support/releases", "page", "Firebase release notes"}},
	"platform:aws-lambda":         {{"https://docs.aws.amazon.com/lambda/latest/dg/lambda-runtimes.html", "page", "AWS Lambda runtimes"}},
	"github-actions:runner":       {{"https://github.blog/changelog/label/actions/", "page", "GitHub Changelog: Actions"}},

	// Container images follow the releases of what they package.
	"docker:python": {{"https://www.python.org/downloads/", "page", "Python releases and their status"}},
	"docker:node":   {{"https://nodejs.org/en/about/previous-releases", "page", "Node.js release schedule"}},
	"docker:golang": {{"https://go.dev/doc/devel/release", "page", "Go release history"}},
	"docker:alpine": {{"https://alpinelinux.org/releases/", "page", "Alpine Linux releases and support"}},
	"docker:ruby":   {{"https://www.ruby-lang.org/en/downloads/branches/", "page", "Ruby maintenance branches"}},
	"docker:php":    {{"https://www.php.net/supported-versions.php", "page", "PHP supported versions"}},
}

// knownRepos are GitHub repos that publish a dependency's changes.
var knownRepos = map[string][]string{
	"github-actions:runner": {"actions/runner-images"},
}

// githubChangelog announces deprecations of GitHub's own actions.
var githubChangelog = candidate{url: "https://github.blog/changelog/label/actions/", kind: "page", title: "GitHub Changelog: Actions",
	foundBy: "known official source"}

// eolRuntimes and eolImages map runtimes and container images to their
// endoflife.date product names.
var (
	eolRuntimes = map[string]string{
		"python": "python", "nodejs": "nodejs", "go": "go", "ruby": "ruby", "php": "php", "dotnet": "dotnet",
		"rust": "rust", "deno": "deno", "bun": "bun", "aws-lambda": "aws-lambda",
	}
	eolImages = map[string]string{
		"python": "python", "node": "nodejs", "golang": "go", "alpine": "alpine-linux", "debian": "debian",
		"ubuntu": "ubuntu", "postgres": "postgresql", "redis": "redis", "nginx": "nginx", "mysql": "mysql",
		"mongo": "mongodb", "ruby": "ruby", "php": "php", "eclipse-temurin": "eclipse-temurin", "rabbitmq": "rabbitmq",
		"memcached": "memcached", "rust": "rust", "denoland/deno": "deno", "oven/bun": "bun",
	}
)

// EOLProduct is the endoflife.date product for a runtime or container
// image, or "". End-of-life dates are read from endoflife.date directly: it
// gathers them from each project, so it is a data source, not an official
// source to be judged.
func EOLProduct(it model.StackItem) string {
	switch it.Kind {
	case model.ItemKindImage:
		return eolImages[it.Name]
	case model.ItemKindRuntime:
		return eolRuntimes[it.Name]
	}
	return ""
}
