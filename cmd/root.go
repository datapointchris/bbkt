// Package cmd is bbkt's command tree: the pr and config nouns and their verbs.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/datapointchris/goclikit"
	"github.com/datapointchris/goselfupdate/autoupdate"
	"github.com/datapointchris/gotermstyle/cobrahelp"
	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/datapointchris/bbkt/bitbucket"
	"github.com/datapointchris/bbkt/config"
)

var (
	repoSpec   string
	remoteName string
	noInput    bool
)

var rootCmd = &cobra.Command{
	Use:   "bbkt",
	Short: "Work Bitbucket Data Center pull requests from the terminal",
	Long: `bbkt drives the pull request lifecycle on a self-hosted Bitbucket Data Center
instance.

Start with bbkt pr list --reviewing for what waits on your review, or
bbkt pr list --mine for where your own pull requests stand. Both ask
Bitbucket's cross-repo views and answer from any directory; a bare
bbkt pr list shows only the repository you are standing in. A cross-repo row's
id belongs to its REPO column, so follow it with -R:
bbkt pr view 42 -R PROJ/service.

Commands follow the shape: bbkt pr VERB [ID] — the noun is always "pr", so a
create → review → merge loop changes only the verb. Review comments sit one
level down, as bbkt pr comment VERB [ID].

One rule: an id in brackets is optional. Given, it targets that pull request;
omitted, it targets the open pull request for the checked-out branch. view <id>
is the one verb that requires it.

Where you are is inferred, not configured. The project key and repository slug
come from the git remote, so nothing needs a list of repositories. Every level
is self-documenting: run any partial command with no arguments or --help to see
what comes next.

Exit status: 0 on success, 1 when the run failed, 2 for a mistake in the
command line, 3 when config check found a fault a person must fix, 4 when the
instance gave no answer, and 130 when Ctrl-C was pressed while the editor was
open.`,
	Example: `  bbkt pr list --reviewing   what is waiting on your review, across every repo
  bbkt pr list --mine        your own open pull requests, across every repo
  bbkt pr create             open a pull request from the checked-out branch
  bbkt pr view 42            title, reviewers, and the command to diff it
  bbkt pr merge              merge the pull request for this branch`,
	SilenceErrors: true,
	SilenceUsage:  true,
}

// Execute runs the command line in os.Args and exits the process with the code
// exitCode gives.
func Execute() {
	if err := run(rootCmd, autoupdate.Config{Update: updateConfig()}); err != nil {
		if !errors.Is(err, goclikit.ErrReported) {
			writef(os.Stderr, "%v\n", err)
		}
		os.Exit(exitCode(err))
	}
}

// exitCode is the status a failed run exits with: 2 when the command line was
// wrong, 3 when config check found a fault in the setup, 4 when the instance
// gave no answer, 130 when Ctrl-C reached bbkt while the editor was open, and 1
// for any other failure. 2 is the one a caller retries only with different
// arguments. 3 waits on a person, since bbkt has no command that repairs a
// config. 4 is the one where the same line may work once the instance answers.
func exitCode(err error) int {
	var unreachable *bitbucket.UnreachableError
	switch {
	case errors.Is(err, errInterrupted):
		return 130
	case errors.Is(err, goclikit.ErrUsage):
		return 2
	case errors.As(err, &unreachable):
		return 4
	case errors.Is(err, errCheckIssue):
		return 3
	}
	return 1
}

// run drives root through goclikit's bootstrap and returns its error. Execute
// exits, so a test calls run instead, with the version check suppressed, to read
// the error.
//
// When the instance could not be reached, the error gains the command that
// shows the url and where it came from, once for every command.
func run(root *cobra.Command, config autoupdate.Config) error {
	err := goclikit.Execute(context.Background(), root, config, goclikit.WithNotFound(notFound))
	var unreachable *bitbucket.UnreachableError
	if errors.As(err, &unreachable) && !errors.Is(err, goclikit.ErrReported) {
		return fmt.Errorf("%w; check the url with bbkt config show", err)
	}
	return err
}

// Command groups keep the help readable as verbs accumulate: a flat list mixes
// the domain with the plumbing, and the domain is what someone is looking for.
const (
	groupPullRequests = "pull-requests"
	groupTool         = "tool"
)

func init() {
	rootCmd.AddGroup(
		&cobra.Group{ID: groupPullRequests, Title: "Pull requests"},
		&cobra.Group{ID: groupTool, Title: "Managing bbkt itself"},
	)
	update := goclikit.UpdateCommand(updateConfig())
	update.GroupID = groupTool
	rootCmd.AddCommand(prCmd, configCmd, update, versionCmd)
	cobrahelp.Install(rootCmd)
}

// addNoInputFlag declares --no-input on a command that can prompt. It sits on
// those commands alone, because a root flag would show in the help of commands
// that never prompt.
func addNoInputFlag(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&noInput, "no-input", false, "never prompt; fail naming the flag that would have answered")
}

// canPrompt reports whether a command may ask a question: --no-input is unset
// and stdin is a terminal. Every prompt asks here, so the two cannot drift.
func canPrompt() bool {
	return !noInput && isatty.IsTerminal(os.Stdin.Fd())
}

func newClient() (*bitbucket.Client, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	token, err := cfg.Token()
	if err != nil {
		return nil, err
	}
	return newClientFrom(cfg, token)
}

// newClientFrom builds the client from an already-resolved config, so
// `config check` can report each input as it resolves rather than failing the
// whole setup on one line.
func newClientFrom(cfg *config.Config, token config.Token) (*bitbucket.Client, error) {
	return bitbucket.NewClient(bitbucket.Options{
		BaseURL: cfg.URL,
		Token:   token.Value,
		CAFile:  cfg.CAFile,
	})
}

// resolveRepo prefers an explicit --repo, falling back to the git remote. A
// remote that is missing or unreadable is answered with the two flags that
// reach a repository without it.
func resolveRepo(ctx context.Context) (bitbucket.Repo, error) {
	if repoSpec != "" {
		repo, err := bitbucket.ParseSpec(repoSpec)
		if err != nil {
			return bitbucket.Repo{}, goclikit.UsageError(fmt.Errorf("-R: %w", err))
		}
		return repo, nil
	}
	repo, err := bitbucket.CurrentRepo(ctx, remoteName)
	if err != nil {
		return bitbucket.Repo{}, fmt.Errorf("%w; run inside a clone, name another remote with --remote, "+
			"or target a repository with -R PROJECT/SLUG", err)
	}
	return repo, nil
}

// repoFlags is the -R or --remote a run was given, with a leading space, for a
// command printed for the reader to run next. Without it that command answers
// for the current directory's remote, which is not the repository the run read.
// -R wins over --remote in resolveRepo, so only one of them is carried.
func repoFlags() string {
	switch {
	case repoSpec != "":
		return " -R " + repoSpec
	case remoteName != "origin":
		return " --remote " + remoteName
	}
	return ""
}
