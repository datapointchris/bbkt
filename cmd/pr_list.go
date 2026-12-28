package cmd

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/datapointchris/goclikit"
	"github.com/spf13/cobra"

	"github.com/datapointchris/bbkt/bitbucket"
)

var (
	listJSON      bool
	listLimit     int
	listState     string
	listReviewing bool
	listMine      bool
)

// titleWidth is how much of a title a pr list row shows. A cross-repo row gives
// repoColumnShare of it to the REPO column, so both tables stay the same width.
const (
	titleWidth      = 60
	repoColumnShare = 10
)

var prListCmd = &cobra.Command{
	Use:     "list",
	GroupID: groupRead,
	Short:   "List pull requests",
	Long: "Lists pull requests for the current repository.\n\n" +
		"--reviewing and --mine query Bitbucket's own cross-repository views, so they\n" +
		"work from anywhere and cover every repository on the instance.",
	Example: "  bbkt pr list                             # open pull requests in this repository\n" +
		"  bbkt pr list --reviewing                 # what waits on your review, in every repository\n" +
		"  bbkt pr list --mine --state MERGED -n 5  # five of your own merged pull requests\n" +
		"  bbkt pr list -R PROJ/service --json      # another repository's, as JSON for a script",
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		if listReviewing && listMine {
			return goclikit.UsageError(fmt.Errorf("--reviewing and --mine are mutually exclusive"))
		}
		// Bitbucket's inbox takes no state, so a --state beside --reviewing
		// would be dropped without a word and the rows would not be what was
		// asked for.
		if listReviewing && cmd.Flags().Changed("state") {
			return goclikit.UsageError(fmt.Errorf(
				"--state does not apply to --reviewing; Bitbucket's inbox lists open pull requests only"))
		}
		// Bitbucket answers a state it does not know with its own enum error
		// and exit 1, so the word is checked here, in either case.
		typed := listState
		listState = strings.ToUpper(listState)
		if !slices.Contains(bitbucket.ListStates, listState) {
			return goclikit.UsageError(fmt.Errorf("--state takes %s, got %q", orList(bitbucket.ListStates), typed))
		}
		// Both answers to a --limit the command cannot use are given here,
		// ahead of newClient. A negative is a typing mistake; a zero is a
		// complete request whose answer is known. Neither owes a token, a git
		// remote or a round trip, and reaching newClient for either turns a
		// question that cannot fail into an exit 1.
		if listLimit < 0 {
			return goclikit.UsageError(fmt.Errorf("--limit cannot be negative; 0 is the smallest it takes"))
		}
		if listLimit == 0 {
			if listJSON {
				return emitJSON(cmd, []bitbucket.PullRequest{})
			}
			infof(cmd, "--limit 0 asked for no pull requests; bbkt pr list -n 25 shows the first 25.")
			return nil
		}

		client, err := newClient()
		if err != nil {
			return err
		}

		var prs []bitbucket.PullRequest
		var truncated bool
		crossRepo := listReviewing || listMine
		switch {
		case listReviewing:
			prs, truncated, err = client.ListInbox(ctx, &listLimit)
		case listMine:
			prs, truncated, err = client.ListDashboard(ctx, listState, bitbucket.RoleAuthor, &listLimit)
		default:
			var repo bitbucket.Repo
			repo, err = resolveRepo(ctx)
			if err != nil {
				return err
			}
			prs, truncated, err = client.ListPullRequests(ctx, repo,
				bitbucket.ListOptions{State: listState, Limit: &listLimit})
		}
		if err != nil {
			return err
		}

		if listJSON {
			// stdout holds the array alone. The notice goes to stderr, so a
			// caller reading the array still learns the rows are not all.
			if err := emitJSON(cmd, prs); err != nil {
				return err
			}
			if truncated {
				infof(cmd, "%s", moreBeyondLimit(listLimit))
			}
			return nil
		}

		if len(prs) == 0 {
			if listReviewing {
				infof(cmd, "Nothing waits on your review.")
				return nil
			}
			infof(cmd, "%s", noPullRequests(listState, listMine))
			return nil
		}

		columns := prListColumns(crossRepo)
		cells := make([]string, len(columns))
		table := newTable(cmd.OutOrStdout())
		for i, c := range columns {
			cells[i] = c.header
		}
		writef(table, "%s\n", strings.Join(cells, "\t"))
		for _, pr := range prs {
			for i, c := range columns {
				cells[i] = c.cell(pr)
			}
			writef(table, "%s\n", strings.Join(cells, "\t"))
		}
		if err := table.Flush(); err != nil {
			return err
		}

		// The server said whether rows were left behind, so this reports a fact
		// rather than a guess from the row count. That guess is wrong exactly
		// where a repository holds as many pull requests as the limit: it
		// announces hidden rows and raising --limit produces none.
		if truncated {
			infof(cmd, "\n%s", moreBeyondLimit(listLimit))
		}
		return nil
	},
}

// moreBeyondLimit tells the reader that rows were left behind, and the limit
// that shows more of them.
func moreBeyondLimit(limit int) string {
	return fmt.Sprintf("More pull requests exist beyond --limit %d; bbkt pr list -n %d shows more.", limit, limit*2)
}

// prListColumn is one column of the pr list table: its header and the cell it
// shows for a pull request.
type prListColumn struct {
	header string
	cell   func(bitbucket.PullRequest) string
}

// prListColumns is the one declaration of pr list's table. A cross-repo listing
// adds REPO after ID, because a row's id belongs to its repository, and the
// title gives up repoColumnShare of its width to it.
func prListColumns(crossRepo bool) []prListColumn {
	width := titleWidth
	if crossRepo {
		width -= repoColumnShare
	}
	columns := []prListColumn{
		{"ID", func(pr bitbucket.PullRequest) string { return strconv.Itoa(pr.ID) }},
		{"TITLE", func(pr bitbucket.PullRequest) string { return clip(pr.Title, width) }},
		{"AUTHOR", func(pr bitbucket.PullRequest) string { return pr.Author.User.Name }},
		{"APPROVALS", func(pr bitbucket.PullRequest) string {
			approved, total := pr.ApprovalCount()
			return fmt.Sprintf("%d/%d", approved, total)
		}},
		{"BRANCH", func(pr bitbucket.PullRequest) string { return pr.FromRef.DisplayID }},
	}
	if crossRepo {
		repo := prListColumn{"REPO", func(pr bitbucket.PullRequest) string { return pr.Repo().String() }}
		columns = slices.Insert(columns, 1, repo)
	}
	return columns
}

// noPullRequests names the command that widens the question. An empty listing
// is read by someone who expected rows, and --state is what they have not
// tried; with every state already asked for there is nothing further to offer.
func noPullRequests(state string, mine bool) string {
	subject := "pull requests"
	if mine {
		subject = "pull requests you authored"
	}
	widened, ok := everyStateCommand(state, mine)
	if !ok {
		return "No " + subject + "."
	}
	return fmt.Sprintf("No %s %s; %s includes every state.", strings.ToLower(state), subject, widened)
}

// everyStateCommand repeats an empty listing with every state, over the same
// pull requests: --mine for the ones you authored, and otherwise the repository
// the run read. A listing that already asked for every state has none.
func everyStateCommand(state string, mine bool) (string, bool) {
	if strings.EqualFold(state, bitbucket.StateAll) {
		return "", false
	}
	scope := repoFlags()
	if mine {
		scope = " --mine"
	}
	return "bbkt pr list" + scope + " --state " + bitbucket.StateAll, true
}

// orList joins words as a sentence offers a choice: "a, b, or c".
func orList(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + ", or " + words[len(words)-1]
}

func init() {
	prListCmd.Flags().BoolVar(&listJSON, "json", false, "output pull requests as JSON to stdout")
	prListCmd.Flags().IntVarP(&listLimit, "limit", "n", 25, "maximum number of pull requests to show")
	prListCmd.Flags().StringVarP(&listState, "state", "s", bitbucket.StateOpen,
		orList(bitbucket.ListStates)+"; not with --reviewing, which lists open only")
	prListCmd.Flags().BoolVar(&listReviewing, "reviewing", false, "pull requests awaiting your review, across every repository")
	prListCmd.Flags().BoolVar(&listMine, "mine", false, "pull requests you authored, across every repository")
}
