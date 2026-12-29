package cmd

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/datapointchris/bbkt/bitbucket"
)

var printOnly bool

var prOpenCmd = &cobra.Command{
	Use:     "open [id]",
	GroupID: groupRead,
	Short:   "Open a pull request in the browser",
	Long: "Opens the pull request in a browser. With no id, opens the pull request for\n" +
		"the checked-out branch.\n\n" +
		"The browser is reached through open on macOS, rundll32 on Windows, and\n" +
		"wslview, then xdg-open, elsewhere. With none of them found, the command fails\n" +
		"and its error on stderr carries the URL. --print writes the URL to stdout\n" +
		"instead of opening a browser.",
	Example: "  bbkt pr open 42\n" +
		"  bbkt pr open --print",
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

		pr, err := pullRequestToOpen(ctx, client, repo, args)
		if err != nil {
			return err
		}
		url := pr.URL()
		if url == "" {
			return fmt.Errorf("bitbucket returned no browser link for the pull request")
		}
		if printOnly {
			outf(cmd, "%s", url)
			return nil
		}
		if err := browse(ctx, url); err != nil {
			// The URL rides in the error, on stderr, so a box with no browser
			// opener still hands it over while stdout stays empty on a failed run.
			return fmt.Errorf("%w; open %s by hand, or pass --print", err, url)
		}
		return nil
	},
}

// pullRequestToOpen reads the pull request an id names. With no id it takes the
// checked-out branch's from the listing, whose rows carry the browser link.
func pullRequestToOpen(ctx context.Context, client *bitbucket.Client, repo bitbucket.Repo, args []string) (*bitbucket.PullRequest, error) {
	if len(args) == 0 {
		return pullRequestForCurrentBranch(ctx, client, repo)
	}
	id, err := resolvePullRequestID(ctx, client, repo, args)
	if err != nil {
		return nil, err
	}
	return client.GetPullRequest(ctx, repo, id)
}

func browse(ctx context.Context, url string) error {
	var candidates [][]string
	switch runtime.GOOS {
	case "darwin":
		candidates = [][]string{{"open", url}}
	case "windows":
		candidates = [][]string{{"rundll32", "url.dll,FileProtocolHandler", url}}
	default:
		// wslview comes from wslu and is what actually reaches the Windows
		// browser from WSL; xdg-open is the native-Linux path.
		candidates = [][]string{{"wslview", url}, {"xdg-open", url}}
	}
	for _, c := range candidates {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		// The opener hands the URL over and may still be running when bbkt exits.
		return exec.CommandContext(context.WithoutCancel(ctx), c[0], c[1:]...).Start()
	}
	return fmt.Errorf("no browser opener found (tried %s)", candidateNames(candidates))
}

func candidateNames(candidates [][]string) string {
	names := make([]string, 0, len(candidates))
	for _, c := range candidates {
		names = append(names, c[0])
	}
	return fmt.Sprint(names)
}

func init() {
	prOpenCmd.Flags().BoolVar(&printOnly, "print", false, "print the URL to stdout instead of opening a browser")
}
