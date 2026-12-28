package cmd

import (
	"context"
	"fmt"
	"strconv"

	"github.com/datapointchris/goclikit"
	"github.com/spf13/cobra"

	"github.com/datapointchris/bbkt/bitbucket"
)

func reviewCommand(use, short, status string) *cobra.Command {
	return &cobra.Command{
		Use:     use + " [id]",
		GroupID: groupAct,
		Short:   short,
		Long: short + ".\n\n" +
			"With no id, targets the open pull request for the checked-out branch.\n" +
			"Bitbucket records this as your participant status, so it is visible to\n" +
			"everyone on the pull request and replaces any status you set earlier.",
		Example: fmt.Sprintf("  bbkt pr %s       # the pull request for this branch\n", use) +
			fmt.Sprintf("  bbkt pr %s 42    # a specific pull request", use),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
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
			if err := client.SetReviewStatus(ctx, repo, id, status); err != nil {
				return err
			}
			infof(cmd, "#%d marked %s", id, status)
			return nil
		},
	}
}

// resolvePullRequestID takes an explicit id when given and otherwise finds the
// open pull request for the checked-out branch.
func resolvePullRequestID(ctx context.Context, client *bitbucket.Client, repo bitbucket.Repo, args []string) (int, error) {
	if len(args) == 1 {
		return parsePullRequestID(args[0])
	}
	pr, err := pullRequestForCurrentBranch(ctx, client, repo)
	if err != nil {
		return 0, err
	}
	return pr.ID, nil
}

// parsePullRequestID reads a pull request id typed on the command line. Every
// verb that takes an id reads it here. A word that is not one is a mistake in
// what was typed, so it is a usage error and exits 2.
func parsePullRequestID(arg string) (int, error) {
	id, err := strconv.Atoi(arg)
	if err != nil || id < 1 {
		return 0, goclikit.UsageError(fmt.Errorf("pull request id must be a number from 1, got %q", arg))
	}
	return id, nil
}

func pullRequestForCurrentBranch(ctx context.Context, client *bitbucket.Client, repo bitbucket.Repo) (*bitbucket.PullRequest, error) {
	branch, err := bitbucket.CurrentBranch(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w; give the pull request's id, which bbkt pr list prints", err)
	}
	// Bitbucket narrows the listing to this branch, and an unset Limit reads
	// every row of it. Truncation cannot happen, so the flag is discarded.
	prs, _, err := client.ListPullRequests(ctx, repo, bitbucket.ListOptions{State: bitbucket.StateOpen, SourceBranch: branch})
	if err != nil {
		return nil, err
	}
	for i := range prs {
		// An id counts only within the repository its pull request targets, and
		// this branch can be open against another one. The branch and its
		// repository are checked too, because a listing that ignored the filter
		// would read as a real answer and put a review on the wrong pull request.
		from := prs[i].FromRef
		if from.DisplayID == branch && from.Repository.Repo().Is(repo) && prs[i].Repo().Is(repo) {
			return &prs[i], nil
		}
	}
	return nil, fmt.Errorf("no open pull request from branch %q in %s; give its id, which bbkt pr list%s prints, "+
		"or open one with bbkt pr create%s", branch, repo, repoFlags(), repoFlags())
}
