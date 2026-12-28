package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/datapointchris/goclikit"
	"github.com/datapointchris/goselfupdate/autoupdate"
	"github.com/datapointchris/gotermstyle"
	"github.com/spf13/cobra"

	"github.com/datapointchris/bbkt/bitbucket"
)

var prCommentCmd = goclikit.AsNamespace(&cobra.Command{
	Use:     "comment",
	GroupID: groupComment,
	Short:   "Read and post review comments",
	Long: `Review comments on a pull request: on the pull request itself, on a file, or
on one line of its diff.

Each verb takes the pull request's [id] the way the other pr verbs do, and
without one targets the open pull request for the checked-out branch. A
comment's own id is the number comment list prints beside it; reply takes it
as --to.

A line comment sits on one side of the diff. new is the file as the pull request
leaves it, where an added line lives. old is the file before it, where a removed
line lives. An unchanged line is on both, numbered on each.

The body comes from --body, --body-file, or --body-file - for stdin. Without
one, on a terminal, $VISUAL, $EDITOR, or vi opens the way git commit does. Off a
terminal, or under --no-input, a missing body is refused before anything is
sent.`,
	Example: `  bbkt pr comment list 42                          every thread and its ids
  bbkt pr comment create 42 --path a.go --line 40  line 40 of the new a.go
  bbkt pr comment reply 42 --to 1001               answer comment 1001`,
})

func init() {
	prCommentCmd.AddCommand(prCommentListCmd, prCommentCreateCmd, prCommentReplyCmd)
	goclikit.WithRecoveryHints(prCommentCmd, prCommentRecoveryHints...)
}

// prCommentRecoveryHints are pr's own with one more after the pull request
// list, because a 404 here can be the comment a reply answers as well as the
// pull request.
var prCommentRecoveryHints = slices.Insert(slices.Clone(prRecoveryHints), 1,
	"List a pull request's comments and their ids: bbkt pr comment list <id>")

var commentListJSON bool

var prCommentListCmd = &cobra.Command{
	Use:   "list [id]",
	Short: "Show a pull request's comment threads",
	Long: "Shows every comment thread on a pull request, with each reply under the comment\n" +
		"it answers. Comments on the pull request itself come first, then comments on\n" +
		"files and lines, ordered by path and line under the place each one is anchored.\n\n" +
		"The number on each comment's first row is its id, which reply takes as --to.\n" +
		"A marker after the date says the comment is a task, resolved, pending (a draft\n" +
		"only you see), or outdated (its line changed after it was written).",
	Example: "  bbkt pr comment list            # the threads on this branch's pull request\n" +
		"  bbkt pr comment list 42         # every thread on #42, with the ids reply takes\n" +
		"  bbkt pr comment list 42 --json  # the same threads as JSON, for a script",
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
		threads, err := client.ListCommentThreads(ctx, repo, id)
		if err != nil {
			return err
		}

		if commentListJSON {
			return emitJSON(cmd, threads)
		}
		if len(threads) == 0 {
			infof(cmd, "No comments on #%d.", id)
			return nil
		}
		writeThreads(cmd.OutOrStdout(), threads, min(gotermstyle.Columns(), commentWidth))
		return nil
	},
}

// commentWidth is the widest a comment list line runs, so review prose reads
// whole in an 80-column terminal. A narrower terminal narrows it further.
const commentWidth = 80

func writeThreads(out io.Writer, threads []bitbucket.Comment, width int) {
	place := ""
	for i, thread := range threads {
		if i > 0 {
			writef(out, "\n")
		}
		if p := placeOf(thread.Anchor); i == 0 || p != place {
			writef(out, "%s\n", p)
			place = p
		}
		writeComment(out, thread, 1, width)
	}
}

// writeComment prints a comment and its replies. The text sits two columns in
// from its header row and wraps to the width left under that indent.
func writeComment(out io.Writer, c bitbucket.Comment, depth, width int) {
	indent := strings.Repeat("  ", depth)
	textIndent := indent + "  "
	writef(out, "%s%d  %s  %s", indent, c.ID, c.Author.Name, c.Created().Format("2006-01-02 15:04"))
	if marks := commentMarkers(c); len(marks) > 0 {
		writef(out, "  %s", strings.Join(marks, ", "))
	}
	writef(out, "\n")
	for _, line := range strings.Split(c.Text, "\n") {
		for _, piece := range wrapLine(line, width-len(textIndent)) {
			writef(out, "%s\n", strings.TrimRight(textIndent+piece, " "))
		}
	}
	for _, reply := range c.Comments {
		writeComment(out, reply, depth+1, width)
	}
}

func commentMarkers(c bitbucket.Comment) []string {
	var marks []string
	if c.Severity == "BLOCKER" {
		marks = append(marks, "task")
	}
	switch {
	case c.State == "RESOLVED" || c.ThreadResolved:
		marks = append(marks, "resolved")
	case c.State == "PENDING":
		marks = append(marks, "pending")
	}
	if c.Anchor != nil && c.Anchor.Orphaned {
		marks = append(marks, "outdated")
	}
	return marks
}

func placeOf(a *bitbucket.Anchor) string {
	switch {
	case a == nil:
		return "On the pull request"
	case a.Line == 0:
		return string(a.Path)
	default:
		return fmt.Sprintf("%s:%d (%s)", a.Path, a.Line, sideOf(a.FileType))
	}
}

// sides maps the --side words to the anchor's fileType. The words are the
// diff's own old and new, because Bitbucket's FROM and TO run opposite to the
// pull request's from and to branches and read backwards to anyone who knows
// those.
var sides = map[string]string{"new": bitbucket.FileTo, "old": bitbucket.FileFrom}

// sideOf is the --side word for an anchor's fileType, read back from sides. A
// line anchor with no fileType counts in the new file, as Bitbucket reads one.
func sideOf(fileType string) string {
	if fileType == "" {
		fileType = bitbucket.FileTo
	}
	for word, t := range sides {
		if t == fileType {
			return word
		}
	}
	return fileType
}

var (
	createCommentPath     string
	createCommentLine     int
	createCommentSide     string
	createCommentBody     string
	createCommentBodyFile string
	createCommentJSON     bool
)

var prCommentCreateCmd = &cobra.Command{
	Use:   "create [id]",
	Short: "Comment on a pull request, a file, or a diff line",
	Long: "Posts a comment. With no --path it goes on the pull request itself. --path puts\n" +
		"it on a file the pull request changes, and --line on one line of that file's\n" +
		"diff.\n\n" +
		"--line counts in the new file unless --side old says the file before the pull\n" +
		"request, which is where a removed line is numbered. Whether the line was added,\n" +
		"removed or left unchanged is read from Bitbucket's own diff, so the comment\n" +
		"lands where its web view draws that line. A line outside the diff is refused\n" +
		"before the editor opens, as is a path the pull request does not change.\n\n" +
		"--path is the file's path in the repository, as git diff prints it. A moved file\n" +
		"is found by either of its paths.",
	Example: "  bbkt pr comment create 42                                            # on the pull request as a whole\n" +
		"  bbkt pr comment create 42 --path src/parser.go                       # on one file\n" +
		"  bbkt pr comment create 42 --path src/parser.go --line 40             # on line 40 of the new file\n" +
		"  bbkt pr comment create 42 --path src/parser.go --line 37 --side old  # on a removed line\n" +
		"  bbkt pr comment create --path README.md --body-file notes.md         # this branch's, the text from a file",
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		hasLine := cmd.Flags().Changed("line")
		switch {
		case cmd.Flags().Changed("path") && createCommentPath == "":
			return goclikit.UsageError(fmt.Errorf("--path is empty; omit it to comment on the pull request itself"))
		case hasLine && createCommentPath == "":
			return goclikit.UsageError(fmt.Errorf("--line needs --path, the file the line is in"))
		case hasLine && createCommentLine < 1:
			return goclikit.UsageError(fmt.Errorf("--line counts from 1, got %d", createCommentLine))
		case cmd.Flags().Changed("side") && !hasLine:
			return goclikit.UsageError(fmt.Errorf("--side needs --line; a comment on a whole file has no side"))
		}
		fileType, ok := sides[createCommentSide]
		if !ok {
			return goclikit.UsageError(fmt.Errorf("--side takes new or old, got %q", createCommentSide))
		}
		body, err := prepareCommentBody(cmd, createCommentBody, createCommentBodyFile)
		if err != nil {
			return err
		}
		defer body.close()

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

		var anchor *bitbucket.Anchor
		about := []string{fmt.Sprintf("A comment on pull request #%d.", id)}
		if createCommentPath != "" {
			filePath := path.Clean(createCommentPath)
			var lineText string
			anchor, lineText, err = client.ResolveAnchor(ctx, repo, id, filePath, createCommentLine, fileType)
			var notInDiff *bitbucket.LineNotInDiffError
			if errors.As(err, &notInDiff) {
				return lineNotInDiff(id, filePath, fileType, notInDiff)
			}
			var notChanged *bitbucket.PathNotChangedError
			if errors.As(err, &notChanged) {
				return pathNotChanged(ctx, notChanged)
			}
			if err != nil {
				return err
			}
			about = []string{fmt.Sprintf("A comment on %s in pull request #%d.", anchor.Path, id)}
			if anchor.Line != 0 {
				about = []string{
					fmt.Sprintf("A comment on %s in pull request #%d,", placeOf(anchor), id),
					fmt.Sprintf("a line the diff shows as %s:", strings.ToLower(anchor.LineType)),
					"    " + lineText,
				}
			}
		}

		return postComment(cmd, client, repo, id, body, about, createCommentJSON,
			bitbucket.NewComment{Anchor: anchor},
			func(c *bitbucket.Comment) string {
				where := "the pull request"
				if anchor != nil {
					where = placeOf(anchor)
				}
				return fmt.Sprintf("Posted comment %d on #%d, on %s", c.ID, id, where)
			})
	},
}

// lineNotInDiff names the ways out of a line Bitbucket would not draw a
// comment on: see the diff, try the other side, or comment on the file. A line
// past where Bitbucket cut the diff short is on neither side, so the other
// side is not offered.
func lineNotInDiff(id int, filePath, fileType string, e *bitbucket.LineNotInDiffError) error {
	line := e.Line
	side := sideOf(fileType)
	if e.Truncated {
		return fmt.Errorf("the diff Bitbucket returns for %s in #%d stops before line %d on the %s side\n"+
			"  Bitbucket caps the lines a diff returns, and this file's diff reaches the cap\n"+
			"  Print the command that shows the diff: %s\n"+
			"  Drop --line to comment on the whole file",
			filePath, id, line, side, viewCommand(id))
	}
	old := sideOf(bitbucket.FileFrom)
	otherSide := fmt.Sprintf("A removed line is numbered on the %s side: --side %s", old, old)
	if fileType == bitbucket.FileFrom {
		otherSide = fmt.Sprintf("An added line is numbered on the %s side: drop --side %s", sideOf(bitbucket.FileTo), old)
	}
	return fmt.Errorf("line %d of %s is not in #%d's diff on the %s side\n"+
		"  Bitbucket draws a line comment only on a line its diff shows\n"+
		"  Print the command that shows the diff: %s\n"+
		"  %s\n"+
		"  Drop --line to comment on the whole file",
		line, filePath, id, side, viewCommand(id), otherSide)
}

// maxListedChanges is how many changed paths a refused --path lists in full.
// Past it, only the paths sharing the file's name are listed.
const maxListedChanges = 10

// pathNotChanged lists the paths a pull request does change, so a --path that
// missed shows what it should have been. A path typed from a subdirectory is
// the likeliest miss, since --path counts from the repository root.
func pathNotChanged(ctx context.Context, e *bitbucket.PathNotChangedError) error {
	lines := []string{e.Error()}
	prefix := ""
	if repoSpec == "" {
		prefix = bitbucket.WorkTreePrefix(ctx)
	}
	if prefix != "" {
		lines = append(lines, fmt.Sprintf("--path counts from the repository root, not from %s", prefix))
		if slices.Contains(e.Changed, prefix+e.Path) {
			lines = append(lines, fmt.Sprintf("From %s, that file is --path %s", prefix, prefix+e.Path))
			return errors.New(strings.Join(lines, "\n  "))
		}
	}

	name := path.Base(e.Path)
	listed := e.Changed
	heading := fmt.Sprintf("#%d changes:", e.ID)
	if len(e.Changed) > maxListedChanges {
		listed = nil
		for _, changed := range e.Changed {
			if path.Base(changed) == name {
				listed = append(listed, changed)
			}
		}
		heading = fmt.Sprintf("Of the %d files #%d changes, these are named %s:", len(e.Changed), e.ID, name)
	}
	if len(listed) == 0 {
		lines = append(lines,
			fmt.Sprintf("None of the %d files #%d changes is named %s", len(e.Changed), e.ID, name),
			"Print the command that shows the diff: "+viewCommand(e.ID))
		return errors.New(strings.Join(lines, "\n  "))
	}
	lines = append(lines, heading)
	for _, changed := range listed {
		lines = append(lines, "  "+changed)
	}
	return errors.New(strings.Join(lines, "\n  "))
}

func viewCommand(id int) string {
	return fmt.Sprintf("bbkt pr view %d", id) + repoFlags()
}

var (
	replyCommentTo       int
	replyCommentBody     string
	replyCommentBodyFile string
	replyCommentJSON     bool
)

var prCommentReplyCmd = &cobra.Command{
	Use:   "reply [id]",
	Short: "Reply to a comment thread",
	Long: "Posts a reply to the comment --to names, which bbkt pr comment list prints\n" +
		"beside each comment. A reply sits in its thread, so it takes no --path or\n" +
		"--line.\n\n" +
		"The comment is read before the editor opens, so a wrong --to is refused before\n" +
		"you write anything, and the editor shows what you are answering.",
	Example: "  bbkt pr comment reply 42 --to 1001                 # answer comment 1001 in the editor\n" +
		"  bbkt pr comment reply 42 --to 1001 --body 'Done.'  # a short answer, with no editor\n" +
		"  bbkt pr comment reply --to 1001 --body-file -      # this branch's, the answer read from stdin",
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		if replyCommentTo < 1 {
			return goclikit.UsageError(fmt.Errorf("--to takes the id of the comment to answer; bbkt pr comment list prints each one"))
		}
		body, err := prepareCommentBody(cmd, replyCommentBody, replyCommentBodyFile)
		if err != nil {
			return err
		}
		defer body.close()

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
		parent, err := client.GetComment(ctx, repo, id, replyCommentTo)
		if err != nil {
			return err
		}

		about := []string{fmt.Sprintf("A reply in pull request #%d to comment %d by %s:", id, parent.ID, parent.Author.Name)}
		for _, line := range strings.Split(parent.Text, "\n") {
			about = append(about, "    "+line)
		}
		return postComment(cmd, client, repo, id, body, about, replyCommentJSON,
			bitbucket.NewComment{Parent: parent.ID},
			func(c *bitbucket.Comment) string {
				return fmt.Sprintf("Posted comment %d on #%d, replying to %d", c.ID, id, parent.ID)
			})
	},
}

// commentBody is where a comment's text comes from. It is settled before the
// first request, so every refusal that does not need the server comes before
// any work does.
type commentBody struct {
	text   string
	editor []string
	tty    *os.File
}

func (b commentBody) close() {
	if b.tty != nil {
		_ = b.tty.Close()
	}
}

// prepareCommentBody settles where a comment's text comes from: a body flag,
// or else the editor. A comment with no text posts nothing, so an empty body
// flag is refused here.
func prepareCommentBody(cmd *cobra.Command, body, bodyFile string) (commentBody, error) {
	text, given, err := bodyFromFlags(cmd, body, bodyFile)
	switch {
	case err != nil:
		return commentBody{}, err
	case given && text != "":
		return commentBody{text: text}, nil
	case given && bodyFile != "":
		return commentBody{}, fmt.Errorf("--body-file %s is empty; nothing to post", bodyFile)
	case given:
		return commentBody{}, goclikit.UsageError(fmt.Errorf("--body is empty; nothing to post"))
	}
	if !canPrompt() {
		return commentBody{}, goclikit.UsageError(fmt.Errorf(
			"no comment body without a terminal; pass --body TEXT, --body-file FILE, or --body-file - to read stdin"))
	}
	editor, err := editorCommand()
	if err != nil {
		return commentBody{}, fmt.Errorf("%w, or pass --body or --body-file", err)
	}
	tty, err := openTerminal()
	if err != nil {
		return commentBody{}, goclikit.UsageError(fmt.Errorf(
			"no terminal to open the editor on (%w); pass --body TEXT, --body-file FILE, or --body-file - to read stdin", err))
	}
	return commentBody{editor: editor, tty: tty}, nil
}

// bodyFromFlags reads the text that --body or --body-file gives. Every command
// that takes the pair reads it here, so each refuses both together, reads "-"
// as stdin, and trims the text the same way. given is false when neither flag
// was passed. Whether an empty text is allowed is the caller's to decide.
func bodyFromFlags(cmd *cobra.Command, body, bodyFile string) (text string, given bool, err error) {
	hasBody := cmd.Flags().Changed("body")
	switch {
	case hasBody && bodyFile != "":
		return "", false, goclikit.UsageError(fmt.Errorf("--body and --body-file are mutually exclusive"))
	case hasBody:
		return trimBody(body), true, nil
	case bodyFile == "":
		return "", false, nil
	}
	var data []byte
	if bodyFile == "-" {
		data, err = io.ReadAll(cmd.InOrStdin())
	} else {
		data, err = os.ReadFile(bodyFile)
	}
	if err != nil {
		return "", false, fmt.Errorf("reading --body-file: %w", err)
	}
	return trimBody(string(data)), true, nil
}

// trimBody drops blank lines before the text and whitespace after it. Spaces
// opening the first line stay, since Markdown reads them as a code block.
func trimBody(text string) string {
	text = strings.TrimRight(text, " \t\r\n")
	for {
		first, rest, found := strings.Cut(text, "\n")
		if !found || strings.TrimSpace(first) != "" {
			return text
		}
		text = rest
	}
}

// scissors is git's own cut line. Everything from it down is left out of the
// comment, which lets the template quote what is being answered in Markdown,
// where a # line is a heading and cannot be the comment marker git uses.
const scissors = "# ------------------------ >8 ------------------------"

// composeInEditor opens a template in the editor and returns the comment and
// the file it was written in, which the caller removes once the comment is
// posted and keeps when it is not.
//
// The file sits under bbkt's XDG state directory rather than the temporary
// directory. A failed post tells the user to post it from there later, and a
// temporary directory may be emptied before they do.
func composeInEditor(ctx context.Context, editor []string, tty *os.File, about []string) (text, file string, err error) {
	dir := filepath.Join(autoupdate.StateHome(), "bbkt", "comments")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	f, err := os.CreateTemp(dir, "comment-*.md")
	if err != nil {
		return "", "", err
	}
	file = f.Name()

	var template strings.Builder
	template.WriteString("\n" + scissors + "\n")
	template.WriteString("# Everything from the line above down is left out of the comment.\n")
	template.WriteString("# An empty comment posts nothing.\n#\n")
	for _, line := range about {
		template.WriteString(strings.TrimRight("# "+line, " ") + "\n")
	}
	if _, err := f.WriteString(template.String()); err != nil {
		_ = f.Close()
		_ = os.Remove(file)
		return "", "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(file)
		return "", "", err
	}

	if err := runEditor(ctx, editor, tty, file); err != nil {
		_ = os.Remove(file)
		return "", "", fmt.Errorf("the editor exited with an error, so nothing was posted: %w", err)
	}
	written, err := os.ReadFile(file)
	if err != nil {
		return "", "", err
	}
	kept, _, _ := strings.Cut(string(written), scissors)
	text = trimBody(kept)
	if text == "" {
		_ = os.Remove(file)
		return "", "", fmt.Errorf("the comment is empty, so nothing was posted")
	}
	return text, file, nil
}

// postComment composes the body if the editor writes it, posts the comment and
// reports it. A failed post after an editing session keeps what was written,
// and says where, so the work survives the refusal.
func postComment(
	cmd *cobra.Command,
	client *bitbucket.Client,
	repo bitbucket.Repo,
	id int,
	body commentBody,
	about []string,
	asJSON bool,
	comment bitbucket.NewComment,
	posted func(*bitbucket.Comment) string,
) error {
	ctx := cmd.Context()
	comment.Text = body.text
	file := ""
	if body.editor != nil {
		var err error
		comment.Text, file, err = composeInEditor(ctx, body.editor, body.tty, about)
		if err != nil {
			return err
		}
	}

	created, err := client.CreateComment(ctx, repo, id, comment)
	if err != nil {
		if file != "" {
			if writeErr := os.WriteFile(file, []byte(comment.Text+"\n"), 0o600); writeErr == nil {
				infof(cmd, "The comment is kept in %s; post it with --body-file %s", file, file)
			}
		}
		return err
	}
	if file != "" {
		_ = os.Remove(file)
	}

	if asJSON {
		return emitJSON(cmd, commentDocument{SchemaVersion: commentSchemaVersion, Comment: created})
	}
	infof(cmd, "%s", posted(created))
	return nil
}

// commentSchemaVersion is the schema_version pr comment create and reply print
// with --json, and the const in schemas/pr-comment.schema.json. It moves when a
// field goes or changes meaning, and stays when one is added.
const commentSchemaVersion = 1

type commentDocument struct {
	SchemaVersion int `json:"schema_version"`
	*bitbucket.Comment
}

func init() {
	prCommentListCmd.Flags().BoolVar(&commentListJSON, "json", false, "output the comment threads as JSON to stdout")

	prCommentCreateCmd.Flags().StringVar(&createCommentPath, "path", "", "the file to comment on, as git diff names it")
	prCommentCreateCmd.Flags().IntVar(&createCommentLine, "line", 0, "the line of --path to comment on")
	prCommentCreateCmd.Flags().StringVar(&createCommentSide, "side", "new", "which file --line counts in: new, or old for a removed line")
	prCommentCreateCmd.Flags().StringVarP(&createCommentBody, "body", "b", "", "the comment's text (default: written in $VISUAL, $EDITOR, or vi)")
	prCommentCreateCmd.Flags().StringVar(&createCommentBodyFile, "body-file", "", "read the comment from a file, or - for stdin (default: written in $VISUAL, $EDITOR, or vi)")
	prCommentCreateCmd.Flags().BoolVar(&createCommentJSON, "json", false, "output the posted comment as JSON to stdout")

	prCommentReplyCmd.Flags().IntVar(&replyCommentTo, "to", 0, "the id of the comment to answer")
	prCommentReplyCmd.Flags().StringVarP(&replyCommentBody, "body", "b", "", "the reply's text (default: written in $VISUAL, $EDITOR, or vi)")
	prCommentReplyCmd.Flags().StringVar(&replyCommentBodyFile, "body-file", "", "read the reply from a file, or - for stdin (default: written in $VISUAL, $EDITOR, or vi)")
	prCommentReplyCmd.Flags().BoolVar(&replyCommentJSON, "json", false, "output the posted reply as JSON to stdout")
	addNoInputFlag(prCommentCreateCmd)
	addNoInputFlag(prCommentReplyCmd)
}
