package mapper

import (
	"path"
	"regexp"
	"strings"

	"github.com/njts/omnidelta/internal/model"
)

var (
	fromRE         = regexp.MustCompile(`(?i)^\s*FROM\s+(?:--\S+\s+)*(\S+)(?:\s+AS\s+(\S+))?`)
	argRE          = regexp.MustCompile(`(?i)^\s*ARG\s+([A-Za-z_][A-Za-z0-9_]*)(?:=(\S*))?`)
	argRefRE       = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)(?::?-([^}]*))?\}?`)
	composeImageRE = regexp.MustCompile(`^\s*image:\s*["']?([^"'\s#]+)`)
)

func isDockerfile(base string) bool {
	b := strings.ToLower(base)
	return b == "dockerfile" || b == "containerfile" || strings.HasPrefix(b, "dockerfile.") || strings.HasSuffix(b, ".dockerfile")
}

func isCompose(base string) bool {
	b := strings.ToLower(base)
	if ext := path.Ext(b); ext != ".yml" && ext != ".yaml" {
		return false
	}
	return strings.HasPrefix(b, "docker-compose") || strings.HasPrefix(b, "compose.") || strings.Contains(b, ".compose.")
}

func imageItem(ref string, ev model.Evidence) model.StackItem {
	name, version := splitImage(ref)
	return model.StackItem{Kind: model.ItemKindImage, Ecosystem: "docker", Name: name, Version: version, Direct: true,
		Evidence: []model.Evidence{ev}}
}

// splitImage splits an image reference into a name and a tag. Docker Hub
// prefixes are dropped, so "docker.io/library/node" is "node". An image
// without a tag is "latest"; one pinned only by digest keeps the digest.
func splitImage(ref string) (name, version string) {
	digest := ""
	if i := strings.Index(ref, "@"); i >= 0 {
		ref, digest = ref[:i], ref[i+1:]
	}
	name = ref
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		name, version = ref[:i], ref[i+1:]
	}
	for _, prefix := range []string{"docker.io/library/", "index.docker.io/library/", "docker.io/", "index.docker.io/", "library/"} {
		if s, ok := strings.CutPrefix(name, prefix); ok {
			name = s
			break
		}
	}
	switch {
	case version != "":
	case digest != "":
		version = digest
	default:
		version = "latest"
	}
	return name, version
}

// dockerfile reads the base images of each build stage. ARG defaults are
// filled in; stages built FROM an earlier stage, and scratch, are skipped.
func (m *mapping) dockerfile(p string) {
	f := m.read(p, m.lim.MaxFileSize, false)
	if f == nil {
		return
	}
	args := map[string]string{}
	stages := map[string]bool{}
	for i, line := range f.lines {
		if mm := argRE.FindStringSubmatch(line); mm != nil {
			if mm[2] != "" {
				args[mm[1]] = strings.Trim(mm[2], `"'`)
			}
			continue
		}
		mm := fromRE.FindStringSubmatch(line)
		if mm == nil {
			continue
		}
		ref := expandArgs(mm[1], args)
		lower := strings.ToLower(ref)
		skip := lower == "scratch" || stages[lower] || strings.Contains(ref, "$")
		if mm[2] != "" {
			stages[strings.ToLower(mm[2])] = true
		}
		if skip {
			continue
		}
		_, version := splitImage(ref)
		m.add(imageItem(ref, f.ev(i+1, version, ref)))
	}
}

func expandArgs(s string, args map[string]string) string {
	return argRefRE.ReplaceAllStringFunc(s, func(ref string) string {
		mm := argRefRE.FindStringSubmatch(ref)
		if v, ok := args[mm[1]]; ok {
			return v
		}
		if mm[2] != "" {
			return mm[2]
		}
		return ref
	})
}

// compose reads the images a Compose file runs.
func (m *mapping) compose(p string) {
	f := m.read(p, m.lim.MaxFileSize, false)
	if f == nil {
		return
	}
	for i, line := range f.lines {
		mm := composeImageRE.FindStringSubmatch(line)
		if mm == nil || strings.Contains(mm[1], "$") {
			continue
		}
		_, version := splitImage(mm[1])
		m.add(imageItem(mm[1], f.ev(i+1, version, mm[1])))
	}
}
