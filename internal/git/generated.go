package git

import (
	"context"
	"path"
	"strings"

	"github.com/aholstenson/quickreview/internal/diff"
)

// lockfiles has the names of files that package managers write.
var lockfiles = map[string]bool{
	".terraform.lock.hcl":         true,
	"Cargo.lock":                  true,
	"Cartfile.resolved":           true,
	"Chart.lock":                  true,
	"Gemfile.lock":                true,
	"MODULE.bazel.lock":           true,
	"Package.resolved":            true,
	"Pipfile.lock":                true,
	"Podfile.lock":                true,
	"buildscript-gradle.lockfile": true,
	"bun.lock":                    true,
	"bun.lockb":                   true,
	"cabal.project.freeze":        true,
	"composer.lock":               true,
	"conda-lock.yml":              true,
	"deno.lock":                   true,
	"devbox.lock":                 true,
	"flake.lock":                  true,
	"gems.locked":                 true,
	"go.sum":                      true,
	"go.work.sum":                 true,
	"gradle.lockfile":             true,
	"mise.lock":                   true,
	"mix.lock":                    true,
	"npm-shrinkwrap.json":         true,
	"package-lock.json":           true,
	"packages.lock.json":          true,
	"paket.lock":                  true,
	"pdm.lock":                    true,
	"pixi.lock":                   true,
	"pnpm-lock.yaml":              true,
	"poetry.lock":                 true,
	"pubspec.lock":                true,
	"pylock.toml":                 true,
	"rebar.lock":                  true,
	"shard.lock":                  true,
	"stack.yaml.lock":             true,
	"uv.lock":                     true,
	"yarn.lock":                   true,
}

// markGenerated finds the generated files in the lists. The attribute
// linguist-generated decides. Without it, only lockfiles are generated.
//
// git reads the attributes from the working tree, also for the files of an old
// commit. When git cannot read them, only the names of the files count.
func (r *Repo) markGenerated(ctx context.Context, lists ...[]diff.File) {
	generated := map[string]bool{}
	var in strings.Builder
	for _, files := range lists {
		for i := range files {
			p := files[i].Path
			if _, ok := generated[p]; !ok {
				generated[p] = lockfiles[path.Base(p)]
				in.WriteString(p + "\x00")
			}
		}
	}
	if len(generated) == 0 {
		return
	}
	out, err := r.run(ctx, &command{stdin: strings.NewReader(in.String())}, "check-attr", "--stdin", "-z", "linguist-generated")
	if err == nil {
		// Each result has the path, the name of the attribute and its value.
		parts := strings.Split(out, "\x00")
		for i := 0; i+2 < len(parts); i += 3 {
			if value := parts[i+2]; value != "unspecified" {
				generated[parts[i]] = value == "set" || value == "true"
			}
		}
	}
	for _, files := range lists {
		for i := range files {
			files[i].Generated = generated[files[i].Path]
		}
	}
}
