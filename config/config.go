// Package config resolves bbkt's settings from its config file and environment
// variables, and records which input supplied each one.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// Config holds the resolved settings. Settings names the config.toml key and
// environment variable behind each field.
type Config struct {
	URL                 string
	TokenFile           string
	DefaultTargetBranch string
	CAFile              string

	Sources Sources
}

// Setting is one config.toml key, the environment variable that overrides it,
// and the Config fields its value and the input that supplied it land in. Doc
// and Sample are what `bbkt config example` prints for it.
type Setting struct {
	Key     string
	Env     string // empty where no environment variable overrides the key
	Default string // empty where the setting has no built-in default
	Doc     string // the example's comment above the key, without the Override line
	Sample  string // the example's value; empty where it shows the default
	// SampleCommented writes the example's line commented out, for a setting
	// most instances leave unset.
	SampleCommented bool
	Value           *string
	Source          *string
}

// Settings is the one list of bbkt's settings, in the order `config show`
// reports them and `config example` prints them. Resolve reads the file and the
// environment through it, so a new setting is a Config field, a Sources field
// and a row here.
func (c *Config) Settings() []Setting {
	return []Setting{
		{
			Key: "url", Env: "BBKT_URL",
			Doc: "The Bitbucket Data Center base URL: scheme and host only, no /rest path and no\n" +
				"trailing slash.",
			Sample: "https://bitbucket.corp.example",
			Value:  &c.URL, Source: &c.Sources.URL,
		},
		{
			Key: "token_file", Env: "BBKT_TOKEN_FILE",
			Doc: "A file holding an HTTP access token, mode 0600. Create the token in Bitbucket\n" +
				"under: profile picture -> Manage account -> HTTP access tokens.\n" +
				"\n" +
				"It must be a personal token. Project- and repository-scoped tokens cannot merge\n" +
				"a pull request, because a merge creates a commit and that needs a real user\n" +
				"identity.\n" +
				"\n" +
				"There is deliberately no --token flag: a flag value lands in ps output and\n" +
				"shell history. BBKT_TOKEN supplies the token itself for one invocation.",
			Sample: "~/.config/bbkt/token",
			Value:  &c.TokenFile, Source: &c.Sources.TokenFile,
		},
		{
			Key: "default_target_branch", Default: "main",
			Doc: "The branch `bbkt pr create` targets when --target is not given. Set this to\n" +
				"whatever your instance actually merges into — a Data Center instance running\n" +
				"gitflow usually wants \"develop\" here, not \"main\".",
			Value: &c.DefaultTargetBranch, Source: &c.Sources.DefaultTargetBranch,
		},
		{
			Key: "ca_file", Env: "BBKT_CA_FILE",
			Doc: "Only when the instance terminates TLS with an internally-issued certificate.\n" +
				"The CA is added to the system pool for bbkt's requests; there is deliberately\n" +
				"no option to skip verification.",
			// An active path to a certificate that is not there fails every command.
			Sample: "/etc/ssl/certs/corp-root-ca.pem", SampleCommented: true,
			Value: &c.CAFile, Source: &c.Sources.CAFile,
		},
	}
}

// Sources records which input supplied each field: config.toml, the field's
// environment variable, its built-in default, or nothing. The resolved value
// keeps no trace of which won, and that is the question `bbkt config show`
// exists to answer. BBKT_TOKEN supplies the token itself rather than a field,
// so Token reports its source and no field here does.
type Sources struct {
	URL                 string
	TokenFile           string
	DefaultTargetBranch string
	CAFile              string
}

// What Sources reports for an origin that is not an environment variable; those
// name themselves.
const (
	SourceFile    = "config.toml"
	SourceDefault = "built-in default"
	SourceUnset   = "unset"
)

// ErrNoURL is a sentinel; the path in the wrapped message moves with
// XDG_CONFIG_HOME, so it cannot be baked into the error at package init.
var ErrNoURL = errors.New("no Bitbucket URL configured")

// Path reports where bbkt reads its config.
//
// XDG_CONFIG_HOME is read directly rather than through os.UserConfigDir, which
// returns ~/Library/Application Support on darwin. bbkt keeps its config under
// ~/.config on every platform, because a config path that moves with the OS
// would make a dotfile synced between a Mac and a Linux box wrong on one of them.
func Path() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "bbkt", "config.toml")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.Getenv("HOME")
	}
	return filepath.Join(home, ".config", "bbkt", "config.toml")
}

// Dir is the directory the config file lives in, and where `config init` puts
// the token file it writes.
func Dir() string { return filepath.Dir(Path()) }

// DefaultTokenPath is the token_file a config written by `config init` points at.
func DefaultTokenPath() string { return filepath.Join(Dir(), "token") }

// Resolve reads the config file if present and applies environment overrides,
// requiring nothing to be set. A missing file is not an error — every field has
// an env equivalent, so a fresh machine can run entirely from the environment.
//
// Separate from Load because `config show` has to describe a config that does
// not work yet: refusing to resolve an incomplete one would fail exactly when
// someone is trying to find out what is incomplete about it.
func Resolve() (*Config, error) {
	cfg := &Config{}
	settings := cfg.Settings()
	for _, setting := range settings {
		*setting.Value = setting.Default
		*setting.Source = SourceUnset
		if setting.Default != "" {
			*setting.Source = SourceDefault
		}
	}

	data, err := os.ReadFile(Path())
	switch {
	case err == nil:
		// Each key is decoded on its own so its presence is known: a key written
		// in the file and a key left at its default are indistinguishable once
		// decoded, and `default_target_branch = "main"` is exactly that case.
		var keys map[string]toml.Primitive
		meta, err := toml.Decode(string(data), &keys)
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", Path(), err)
		}
		for _, setting := range settings {
			value, ok := keys[setting.Key]
			if !ok {
				continue
			}
			if err := meta.PrimitiveDecode(value, setting.Value); err != nil {
				return nil, fmt.Errorf("parsing %s: %s: %w", Path(), setting.Key, err)
			}
			*setting.Source = SourceFile
		}
	case !os.IsNotExist(err):
		return nil, fmt.Errorf("reading %s: %w", Path(), err)
	}

	for _, setting := range settings {
		if setting.Env == "" {
			continue
		}
		if v := os.Getenv(setting.Env); v != "" {
			*setting.Value = v
			*setting.Source = "$" + setting.Env
		}
	}

	cfg.URL = strings.TrimRight(cfg.URL, "/")
	return cfg, nil
}

// Load resolves the config and requires the one field every command that talks
// to Bitbucket needs.
func Load() (*Config, error) {
	cfg, err := Resolve()
	if err != nil {
		return nil, err
	}
	if cfg.URL == "" {
		// A config that exists is one `config init` refuses to touch, so pointing
		// at init would send someone to a command that declines to help them.
		next := "run `bbkt config init` to create " + Path()
		if _, err := os.Stat(Path()); err == nil {
			next = "set url in " + Path() + " (`bbkt config edit`)"
		}
		return nil, fmt.Errorf("%w: %s, or set BBKT_URL", ErrNoURL, next)
	}
	if err := checkURL(cfg.URL, cfg.Sources.URL); err != nil {
		return nil, err
	}
	return cfg, nil
}

// checkURL refuses a url that cannot name an instance: one with no http or
// https scheme, or no host. Without the check, Go's HTTP client answers the
// first request with its own words for the scheme, which name neither the
// setting nor the fix.
func checkURL(raw, source string) error {
	parsed, err := url.Parse(raw)
	if err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" {
		return nil
	}
	fix := "fix it with `bbkt config edit`, or set BBKT_URL"
	if source == "$BBKT_URL" {
		fix = "fix BBKT_URL"
	}
	// A bare host:port parses as a scheme, so the missing separator is the test.
	if !strings.Contains(raw, "://") {
		return fmt.Errorf("url %q in %s needs a scheme, such as https://%s; %s", raw, source, raw, fix)
	}
	return fmt.Errorf("url %q in %s is not an http or https address, such as %s; %s", raw, source, URLPlaceholder, fix)
}

// Token is a resolved access token and the input that supplied it, so
// `bbkt config show` can report where it came from without printing the value.
type Token struct {
	Value  string
	Source string
}

// EnvironmentToken is the token BBKT_TOKEN supplies, and whether it supplies
// one. Where it does, it wins over any token file, so every caller asks here
// rather than reading the variable itself.
func EnvironmentToken() (string, bool) {
	v := os.Getenv("BBKT_TOKEN")
	if v == "" {
		return "", false
	}
	return strings.TrimSpace(v), true
}

// Token resolves the HTTP access token. BBKT_TOKEN wins so a shell can supply it
// per-invocation; otherwise it comes from a file. There is deliberately no flag —
// a flag value lands in ps output and shell history.
func (c *Config) Token() (Token, error) {
	if v, ok := EnvironmentToken(); ok {
		return Token{Value: v, Source: "$BBKT_TOKEN"}, nil
	}

	path, err := c.TokenPath()
	if err != nil {
		return Token{}, err
	}
	if path == "" {
		return Token{}, fmt.Errorf("no token: run `bbkt config init`, or set BBKT_TOKEN or token_file in %s", Path())
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return Token{}, fmt.Errorf("reading token_file: %w", err)
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return Token{}, fmt.Errorf("token_file %s is empty", path)
	}
	return Token{Value: token, Source: path}, nil
}

// TokenPath is token_file with ~ expanded, or empty when none is configured.
func (c *Config) TokenPath() (string, error) {
	if c.TokenFile == "" {
		return "", nil
	}
	return ExpandHome(c.TokenFile)
}

// ExpandHome resolves a leading ~/ against the home directory. Only the leading
// form — a ~ anywhere else in a path is a literal character, and treating it
// otherwise would mangle a legitimate filename.
func ExpandHome(path string) (string, error) {
	if !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, path[2:]), nil
}

// Init writes a starter config at Path. It never rewrites an existing file:
// config.toml is the only place the instance URL is recorded, and re-scaffolding
// it would be data loss. Callers check for the file first and report; this
// checks again because the answer to "does it exist" goes stale.
func Init(url, tokenPath string) error {
	if _, err := os.Stat(Path()); err == nil {
		return fmt.Errorf("%s already exists", Path())
	} else if !os.IsNotExist(err) {
		return err
	}

	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	// A URL nobody supplied is written commented out rather than empty, so the
	// file names the thing to fill in and `config show` still reports it unset.
	urlLine := fmt.Sprintf("url = %q", url)
	if url == "" {
		urlLine = "# url = " + strconv.Quote(URLPlaceholder)
	}
	starter := fmt.Sprintf(starterTemplate, urlLine, shortenHome(tokenPath))
	return os.WriteFile(Path(), []byte(starter), 0o600)
}

// WriteToken writes the token file at 0600, creating its directory. Bitbucket
// rejects nothing about a world-readable token, so nothing but this enforces it.
func WriteToken(path, token string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.TrimSpace(token)+"\n"), 0o600)
}

// shortenHome writes a path back in ~/ form, so a generated config reads like a
// hand-written one and survives being copied to a machine with a different home.
func shortenHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || !strings.HasPrefix(path, home+string(filepath.Separator)) {
		return path
	}
	return "~" + path[len(home):]
}
