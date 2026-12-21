package cmd

import (
	"github.com/datapointchris/goclikit"
	"github.com/spf13/cobra"

	"github.com/datapointchris/bbkt/bitbucket"
)

// Verb groups within `pr`: reading is safe and browsing-shaped, acting changes
// state on the server. Separating them makes the destructive half visible.
// Commenting holds the comment namespace, whose verbs both read and change state.
const (
	groupRead    = "read"
	groupComment = "comment"
	groupAct     = "act"
)

// Bare, `bbkt pr` prints its help. `bbkt pr bogus` exits 2 and names the
// verbs nearest to it.
var prCmd = goclikit.AsNamespace(&cobra.Command{
	Use:     "pr",
	GroupID: groupPullRequests,
	Short:   "Create, review, and merge pull requests",
	Long: `Pull request commands.

The project key and repository slug come from the current directory's git
remote; -R PROJECT/SLUG targets another repository from anywhere.

A bare list answers for this repository alone. --reviewing and --mine ignore the
remote and answer across every repository, so take a row's id together with
the REPO it names: bbkt pr view 42 -R PROJ/service.

Every verb listed with [id] also works without one, in which case it targets the
open pull request for the checked-out branch — so the common case is the short
one. view <id> is the exception, and needs the id.`,
	Example: `  bbkt pr list                    open pull requests in this repository
  bbkt pr list --reviewing        awaiting your review, across every repository
  bbkt pr view 42                 one pull request in detail
  bbkt pr comment list 42         its comment threads, with the ids to reply to
  bbkt pr approve                 approve this branch's pull request
  bbkt pr merge 42 --yes          merge without the confirmation prompt`,
})

func init() {
	prCmd.AddGroup(
		&cobra.Group{ID: groupRead, Title: "Reading"},
		&cobra.Group{ID: groupComment, Title: "Commenting"},
		&cobra.Group{ID: groupAct, Title: "Acting"},
	)
	// The verbs sit in the order of the loop the root screen names: find one
	// and read it, then create, review and merge.
	prCmd.AddCommand(
		prListCmd,
		prViewCmd,
		prOpenCmd,
		prCommentCmd,
		prCreateCmd,
		reviewCommand("approve", "Approve a pull request", bitbucket.StatusApproved),
		reviewCommand("unapprove", "Withdraw approval from a pull request", bitbucket.StatusUnapproved),
		reviewCommand("needs-work", "Mark a pull request as needing work", bitbucket.StatusNeedsWork),
		prMergeCmd,
	)
	goclikit.WithRecoveryHints(prCmd, prRecoveryHints...)

	// Every pr verb resolves its repository through these two, so they belong
	// to the namespace rather than the root.
	prCmd.PersistentFlags().StringVarP(&repoSpec, "repo", "R", "", "target PROJECT/SLUG instead of the current directory's remote")
	prCmd.PersistentFlags().StringVar(&remoteName, "remote", "origin", "git remote to read the repository from")
}
