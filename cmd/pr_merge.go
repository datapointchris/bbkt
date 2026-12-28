package cmd

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/datapointchris/goclikit"
	"github.com/spf13/cobra"

	"github.com/datapointchris/bbkt/bitbucket"
)

var (
	mergeYes  bool
	mergeHead string
)

// fullCommitID is a git commit id in full, SHA-1 or SHA-256. A prefix is not
// enough: one can be forged to match a reviewed commit's.
var fullCommitID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

var prMergeCmd = &cobra.Command{
	Use:     "merge [id]",
	GroupID: groupAct,
	Short:   "Merge a pull request",
	Long: "Merges a pull request after checking Bitbucket's own merge veto — conflicts,\n" +
		"unmet approval requirements, and failed builds all surface before anything is\n" +
		"written. Every reason Bitbucket gives is listed, and a conflict's refusal\n" +
		"names the git merge that brings the target branch in.\n\n" +
		"--head names the source branch commit you reviewed. If the branch has moved\n" +
		"past it, the merge is refused and nothing is written.\n\n" +
		"With no id, targets the pull request for the checked-out branch.",
	Example: "  bbkt pr merge 42        # merge #42 once you confirm the prompt\n" +
		"  bbkt pr merge 42 --yes  # merge with no prompt, as a script does\n" +
		"  bbkt pr merge 42 --yes --head 8d51122def5632836d1cb1026e879069e10a1e13  # only if the source is still at the reviewed commit",
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		// A prompt on a closed stdin deadlocks the caller with no output and no
		// exit code, so the missing --yes is refused before the first request.
		if !mergeYes && !canPrompt() {
			return goclikit.UsageError(fmt.Errorf("refusing to prompt without a terminal; pass --yes to merge"))
		}
		head := strings.ToLower(mergeHead)
		if head != "" && !fullCommitID.MatchString(head) {
			return goclikit.UsageError(fmt.Errorf(
				"--head takes the full commit id that git rev-parse prints, got %q", mergeHead))
		}
		repo, err := resolveRepo(ctx)
		if err != nil {
			return err
		}
		client, err := newClient()
		if err != nil {
			return err
		}
		id, err := resolvePullRequestID(ctx, client, repo, args)
		if err != nil {
			return err
		}

		status, err := client.CanMerge(ctx, repo, id)
		if err != nil {
			return err
		}
		if !status.CanMerge {
			return mergeRefusal(ctx, client, repo, id, status)
		}

		// The version is read immediately before the merge: Bitbucket uses it for
		// optimistic concurrency, so a stale one fails rather than merging commits
		// that landed since the pull request was last read. That covers only the
		// moment between this read and the merge. The caller read the diff much
		// earlier, so the head it reviewed is checked against this same read.
		pr, err := client.GetPullRequest(ctx, repo, id)
		if err != nil {
			return err
		}
		if head != "" && pr.FromRef.LatestCommit != head {
			return fmt.Errorf("#%d's source branch %s is at %s, not %s; nothing was merged",
				id, pr.FromRef.DisplayID, pr.FromRef.LatestCommit, head)
		}

		if !mergeYes {
			ok, err := confirm(cmd, fmt.Sprintf("Merge #%d %q into %s?", pr.ID, pr.Title, pr.ToRef.DisplayID))
			if err != nil {
				return err
			}
			if !ok {
				infof(cmd, "Aborted.")
				return nil
			}
		}

		merged, err := client.Merge(ctx, repo, id, pr.Version)
		if err != nil {
			return err
		}
		infof(cmd, "Merged #%d into %s", merged.ID, merged.ToRef.DisplayID)
		return nil
	},
}

// mergeRefusal names every reason Bitbucket gave for refusing a merge: a
// conflict with the target branch, then each veto with its detail. A conflict
// is cleared in git, so its refusal ends on the merge that brings the target
// in. The pull request is read only here, to name its branches, so the version
// the merge sends is still read just before it.
func mergeRefusal(ctx context.Context, client *bitbucket.Client, repo bitbucket.Repo, id int, status *bitbucket.MergeStatus) error {
	var reasons []string
	var nextStep string
	if status.Conflicted {
		pr, err := client.GetPullRequest(ctx, repo, id)
		if err != nil {
			return fmt.Errorf("#%d has conflicts and cannot be merged; reading its branches failed: %w", id, err)
		}
		target, _ := diffRefs(remoteName, pr)
		reasons = append(reasons, "conflicts with "+pr.ToRef.DisplayID)
		nextStep = fmt.Sprintf("\n  bring %s in on %s: git merge %s", pr.ToRef.DisplayID, pr.FromRef.DisplayID, shellWord(target))
	}
	for _, v := range status.Vetoes {
		reason := v.SummaryMessage
		if v.DetailedMessage != "" && v.DetailedMessage != v.SummaryMessage {
			reason += " (" + v.DetailedMessage + ")"
		}
		reasons = append(reasons, reason)
	}
	if len(reasons) == 0 {
		return fmt.Errorf("#%d cannot be merged", id)
	}
	return fmt.Errorf("#%d cannot be merged: %s%s", id, strings.Join(reasons, "; "), nextStep)
}

// confirm asks a y/N question on stderr. Its caller has already refused to get
// here without a terminal.
func confirm(cmd *cobra.Command, question string) (bool, error) {
	writef(cmd.ErrOrStderr(), "%s [y/N] ", question)
	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return false, err
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes", nil
}

func init() {
	prMergeCmd.Flags().BoolVar(&mergeYes, "yes", false, "merge without confirmation")
	prMergeCmd.Flags().StringVar(&mergeHead, "head", "",
		"merge only if the source branch is at this full commit id")
	addNoInputFlag(prMergeCmd)
}
