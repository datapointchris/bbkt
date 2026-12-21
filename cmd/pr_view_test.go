package cmd

import (
	"testing"

	"github.com/datapointchris/bbkt/bitbucket"
)

// A bare target branch resolves to a stale local copy, or to nothing, so the
// diff hint must name both branches as remote-tracking refs on the remote the
// repository was read from. The remote here is not origin, so a hint that
// hard-coded it would fail too.
func TestTheDiffHintNamesBothBranchesOnTheChosenRemote(t *testing.T) {
	pr := &bitbucket.PullRequest{
		FromRef: bitbucket.Ref{DisplayID: "feature/DATA-7_nulls"},
		ToRef:   bitbucket.Ref{DisplayID: "develop"},
	}
	target, source := diffRefs("upstream", pr)
	if target != "upstream/develop" || source != "upstream/feature/DATA-7_nulls" {
		t.Errorf("diffRefs = %q, %q; want upstream/develop, upstream/feature/DATA-7_nulls", target, source)
	}
}

// A branch name is the server's text, and git allows shell syntax in one, so
// the pasted diff line must carry it as one inert word.
func TestABranchNameHoldingShellSyntaxIsQuotedAsOneWord(t *testing.T) {
	for name, want := range map[string]string{
		"origin/feature/DATA-7_nulls": "origin/feature/DATA-7_nulls",
		"origin/x$(touch${IFS}p)":     "'origin/x$(touch${IFS}p)'",
		"origin/it's;id":              `'origin/it'\''s;id'`,
	} {
		if got := shellWord(name); got != want {
			t.Errorf("shellWord(%q) = %s, want %s", name, got, want)
		}
	}
}
