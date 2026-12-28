package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/datapointchris/bbkt/bitbucket"
	"github.com/datapointchris/bbkt/config"
)

var (
	createTitle     string
	createBody      string
	createBodyFile  string
	createTarget    string
	createSource    string
	createReviewers []string
	createJSON      bool
)

var prCreateCmd = &cobra.Command{
	Use:     "create",
	GroupID: groupAct,
	Short:   "Open a pull request from the current branch",
	Long: "Creates a pull request from the checked-out branch.\n\n" +
		"When --title is omitted the branch name becomes the title, with any Jira work\n" +
		"item key preserved — Bitbucket's Jira integration links the pull request by\n" +
		"finding that key in the branch name or title.",
	Example: "  bbkt pr create                                                    # from this branch, titled after it\n" +
		"  bbkt pr create --title 'PROJ-123 fix the parser' --reviewer jdoe  # your own title, and a reviewer asked\n" +
		"  bbkt pr create --body-file notes.md --target develop              # a description from a file, into develop",
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		// A pull request's description may be empty, so an empty body flag
		// is sent as it is.
		body, _, err := bodyFromFlags(cmd, createBody, createBodyFile)
		if err != nil {
			return err
		}

		repo, err := resolveRepo(ctx)
		if err != nil {
			return err
		}

		source := createSource
		if source == "" {
			source, err = bitbucket.CurrentBranch(ctx)
			if err != nil {
				return fmt.Errorf("%w; name the branch to merge with --source BRANCH", err)
			}
		}

		target := createTarget
		if target == "" {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			target = cfg.DefaultTargetBranch
		}
		if source == target {
			return fmt.Errorf("source and target are both %q", source)
		}

		title := createTitle
		if title == "" {
			title = titleFromBranch(source)
		}

		client, err := newClient()
		if err != nil {
			return err
		}
		pr, err := client.CreatePullRequest(ctx, repo, bitbucket.CreateOptions{
			Title:        title,
			Description:  body,
			SourceBranch: source,
			TargetBranch: target,
			Reviewers:    createReviewers,
		})
		if err != nil {
			return err
		}

		if createJSON {
			return emitJSON(cmd, viewDocument{SchemaVersion: viewSchemaVersion, PullRequest: pr})
		}
		infof(cmd, "Created #%d  %s → %s", pr.ID, pr.FromRef.DisplayID, pr.ToRef.DisplayID)
		outf(cmd, "%s", pr.URL())
		return nil
	},
}

var branchWords = strings.NewReplacer("-", " ", "_", " ")

// titleFromBranch turns feature/PROJ-123-fix-the-parser into
// "PROJ-123 fix the parser", keeping the work item key intact so the Jira
// development panel picks the pull request up.
func titleFromBranch(branch string) string {
	name := branch
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}

	key, rest := bitbucket.SplitIssueKey(name)
	words := strings.TrimSpace(branchWords.Replace(strings.Trim(rest, "-_ ")))
	if key == "" {
		return words
	}
	return strings.TrimSpace(key + " " + words)
}

func init() {
	prCreateCmd.Flags().StringVarP(&createTitle, "title", "t", "", "pull request title (default: derived from the branch name)")
	prCreateCmd.Flags().StringVarP(&createBody, "body", "b", "", "pull request description")
	prCreateCmd.Flags().StringVar(&createBodyFile, "body-file", "", "read the description from a file, or - for stdin")
	prCreateCmd.Flags().StringVar(&createTarget, "target", "", "target branch (default: default_target_branch from config)")
	prCreateCmd.Flags().StringVar(&createSource, "source", "", "source branch (default: the checked-out branch)")
	prCreateCmd.Flags().StringSliceVar(&createReviewers, "reviewer", nil, "reviewer username, repeatable")
	prCreateCmd.Flags().BoolVar(&createJSON, "json", false, "output the created pull request as JSON to stdout")
}
