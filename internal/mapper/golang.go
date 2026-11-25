package mapper

import (
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/njts/omnidelta/internal/model"
)

// goMod reads go.mod: the Go version and toolchain, and every required
// module. Modules marked "// indirect" are indirect.
func (m *mapping) goMod(p string) {
	f := m.read(p, m.lim.MaxFileSize, true)
	if f == nil {
		return
	}
	mf, err := modfile.Parse(p, f.data, nil)
	if err != nil {
		if mf, err = modfile.ParseLax(p, f.data, nil); err != nil {
			return
		}
	}
	if mf.Go != nil {
		m.add(runtimeItem("go", mf.Go.Version, false, f.ev(mf.Go.Syntax.Start.Line, mf.Go.Version)))
	}
	if mf.Toolchain != nil {
		v := strings.TrimPrefix(mf.Toolchain.Name, "go")
		m.add(runtimeItem("go", v, false, f.ev(mf.Toolchain.Syntax.Start.Line, mf.Toolchain.Name)))
	}
	for _, r := range mf.Require {
		m.add(model.StackItem{
			Kind: model.ItemKindLibrary, Ecosystem: "Go", Name: r.Mod.Path, Version: r.Mod.Version, Direct: !r.Indirect,
			Evidence: []model.Evidence{f.ev(r.Syntax.Start.Line, r.Mod.Version)},
		})
	}
}
