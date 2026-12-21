package config

import (
	"fmt"
	"strings"
)

// URLPlaceholder stands in for the instance URL wherever bbkt has to write a
// config without being told one.
const URLPlaceholder = "https://bitbucket.example.com"

// starterTemplate is what `bbkt config init` writes: the two fields with no
// working default, and nothing to delete. The annotated version is reference
// material — Example, printed by `bbkt config example` — because a scaffold you
// have to strip most of is worse than a short one you have to add to.
const starterTemplate = `%s
token_file = %q
`

// Example is the fully annotated config, every option exercised. Printed rather
// than written, so it can be read alongside the real file while editing it.
// Each setting's key, comment, Override line and value come from its row in
// Settings.
var Example = renderExample()

const exampleHeader = `# bbkt reads this file from $XDG_CONFIG_HOME/bbkt/config.toml
# (~/.config/bbkt/config.toml unless XDG_CONFIG_HOME says otherwise).
#
# A field whose comment names an Override can be set per-invocation by that
# environment variable instead. A field naming none comes from this file or its default.
# ` + "`bbkt config show`" + ` reports which input won for each one.
`

func renderExample() string {
	var b strings.Builder
	b.WriteString(exampleHeader)
	for _, s := range (&Config{}).Settings() {
		b.WriteString("\n")
		for _, line := range strings.Split(s.Doc, "\n") {
			b.WriteString(strings.TrimRight("# "+line, " ") + "\n")
		}
		if s.Env != "" {
			b.WriteString("# Override: " + s.Env + "\n")
		}
		sample := s.Sample
		if sample == "" {
			sample = s.Default
		}
		line := fmt.Sprintf("%s = %q\n", s.Key, sample)
		if s.SampleCommented {
			line = "# " + line
		}
		b.WriteString(line)
	}
	return b.String()
}
