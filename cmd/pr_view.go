package cmd

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/datapointchris/bbkt/bitbucket"
)

var viewJSON bool

// viewSchemaVersion is the schema_version pr view and pr create print with
// --json, and the const in schemas/pr-view.schema.json. It moves when a field
// goes or changes meaning, and stays when one is added.
const viewSchemaVersion = 1

// viewDocument is what pr view and pr create print with --json: the pull
// request's own fields, with schema_version beside them.
type viewDocument struct {
	SchemaVersion int `json:"schema_version"`
	*bitbucket.PullRequest
}

var prViewCmd = &cobra.Command{
	Use:     "view <id>",
	GroupID: groupRead,
	Short:   "Show a pull request",
	Long: "Shows title, branches, reviewers, and approval state.\n\n" +
		"The diff is deliberately not fetched — `git diff origin/target...origin/source`\n" +
		"renders the same merge-base diff Bitbucket's web view shows, locally and without\n" +
		"the API. The command is printed ready to paste, on the remote --remote names,\n" +
		"with a branch name single-quoted where it holds a character the shell reads.",
	Example: "  bbkt pr view 42         # title, branches, reviewers, and the command to diff it\n" +
		"  bbkt pr view 42 --json  # the same pull request as JSON, for a script",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		id, err := parsePullRequestID(args[0])
		if err != nil {
			return err
		}

		repo, err := resolveRepo(ctx)
		if err != nil {
			return err
		}
		client, err := newClient()
		if err != nil {
			return err
		}
		pr, err := client.GetPullRequest(ctx, repo, id)
		if err != nil {
			return err
		}

		if viewJSON {
			return emitJSON(cmd, viewDocument{SchemaVersion: viewSchemaVersion, PullRequest: pr})
		}

		out := cmd.OutOrStdout()
		approved, total := pr.ApprovalCount()
		writef(out, "#%d  %s\n", pr.ID, pr.Title)
		writef(out, "%s → %s\n", pr.FromRef.DisplayID, pr.ToRef.DisplayID)
		writef(out, "%s by %s · updated %s\n", pr.State, pr.Author.User.Name, pr.Updated().Format("2006-01-02 15:04"))
		writef(out, "approvals %d/%d\n", approved, total)

		if len(pr.Reviewers) > 0 {
			writef(out, "\n")
			table := newTable(out)
			writef(table, "REVIEWER\tSTATUS\n")
			for _, r := range pr.Reviewers {
				status := r.Status
				if status == "" {
					status = bitbucket.StatusUnapproved
				}
				writef(table, "%s\t%s\n", r.User.Name, status)
			}
			if err := table.Flush(); err != nil {
				return err
			}
		}

		if pr.Description != "" {
			writef(out, "\n%s\n", pr.Description)
		}
		if url := pr.URL(); url != "" {
			writef(out, "\n%s\n", url)
		}
		// The merge-base diff is what Bitbucket's web view renders, and git produces it
		// locally without touching the API.
		target, source := diffRefs(remoteName, pr)
		writef(out, "\ndiff: git diff %s...%s\n", shellWord(target), shellWord(source))
		return nil
	},
}

// shellWord writes s as one shell word that a paste runs as written. A branch
// name comes from the server, and git allows $, `, ;, | and parentheses in one,
// so a name holding anything outside the plain set is single-quoted, with an
// embedded quote written as '\”. A plain name stays bare, so the common line
// reads as the git command it is.
func shellWord(s string) string {
	plain := s != ""
	for _, r := range s {
		if !strings.ContainsRune(shellPlain, r) {
			plain = false
			break
		}
	}
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// shellPlain is every character a POSIX shell reads literally outside quotes.
const shellPlain = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._/@%+=:,-"

// diffRefs names the remote-tracking refs of a pull request's target and source
// branches on remote, the pair `git diff target...source` takes.
//
// Remote-tracking refs, not the bare branch names: the target of a pull request
// is usually a long-lived branch nobody checks out, so a bare `develop` either
// does not resolve or resolves to a local copy pinned at whenever it was
// created, and the diff then runs silently against a stale target. remote is
// the one the repository was read from, since --remote can name one other than
// origin.
func diffRefs(remote string, pr *bitbucket.PullRequest) (target, source string) {
	return remote + "/" + pr.ToRef.DisplayID, remote + "/" + pr.FromRef.DisplayID
}

func init() {
	prViewCmd.Flags().BoolVar(&viewJSON, "json", false, "output the pull request as JSON to stdout")
}
