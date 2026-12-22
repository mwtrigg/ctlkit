package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrNotConfigured marks a missing URL or credentials: the user has to configure
// something, which is a usage problem, not an API failure.
var ErrNotConfigured = errors.New("not configured")

// File is the top-level config file structure.
type File[T any] struct {
	CurrentContext string       `yaml:"current_context"`
	Contexts       map[string]T `yaml:"contexts"`
}

// Secret is a credential, besides api_token, that signs a context in: a password
// or a client secret. <TOOL>_<Env> overrides it.
type Secret[T any] struct {
	Env   string
	Field func(*T) *string
}

// Endpoint is an address besides url that a sign-in secret is sent to, such as a
// login server. <TOOL>_<Env> overrides it.
type Endpoint[T any] struct {
	Env   string
	Field func(*T) *string
	// Default is the address used when the context has none.
	Default string
}

// Tool describes one tool's configuration. T is its context type, which embeds Context.
type Tool[T any] struct {
	// Name is the command: it gives the file (~/.config/<name>/config.yaml) and the
	// prefix of the environment variables (<NAME>_URL and so on).
	Name string
	// Shared returns the Context embedded in a tool's context.
	Shared func(*T) *Context

	// Secrets are the sign-in secrets besides api_token.
	Secrets []Secret[T]
	// LoginEndpoints are the other addresses the Secrets are sent to. Leave their
	// variables out of Env: they are applied here, with the same refusal as url.
	LoginEndpoints []Endpoint[T]
	// SecretHint tells the user what to set in the environment when a url from the
	// environment is refused. Empty means <NAME>_API_TOKEN.
	SecretHint string

	// Validate checks the tool's own settings as read from the file. Optional.
	Validate func(*T) error
	// Env applies the tool's own environment variables. Optional.
	Env func(*T)
	// DefaultURL is the url of a context that has none; "" means there is no
	// default. Optional.
	DefaultURL func(*T) string
}

// EnvVar is the name of one of the tool's environment variables.
func (t Tool[T]) EnvVar(suffix string) string { return strings.ToUpper(t.Name) + "_" + suffix }

func (t Tool[T]) getenv(suffix string) string { return os.Getenv(t.EnvVar(suffix)) }

// Check is Context.CheckPermission with this tool's variable named in the message.
func (t Tool[T]) Check(c *T, required string) error {
	return t.Shared(c).CheckPermission(required, t.EnvVar("PERMISSIONS"))
}

// Path is where the config file is looked for.
func (t Tool[T]) Path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home directory: %w", err)
	}
	return filepath.Join(home, ".config", t.Name, "config.yaml"), nil
}

// read returns the config file's bytes, nil when there is no file.
func (t Tool[T]) read() (string, []byte, error) {
	path, err := t.Path()
	if err != nil {
		return "", nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return path, nil, fmt.Errorf("reading config: %w", err)
	}
	return path, data, nil
}

// parse decodes the config file strictly: an unknown key (a misspelt setting) is
// an error rather than a setting that silently does nothing.
func parse[T any](data []byte) (*File[T], error) {
	f := &File[T]{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(f); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	if f.Contexts == nil {
		f.Contexts = make(map[string]T)
	}
	return f, nil
}

// LoadFile reads the config file without requiring a usable context, for listing
// contexts before a url is needed.
func (t Tool[T]) LoadFile() (*File[T], error) {
	_, data, err := t.read()
	if err != nil {
		return nil, err
	}
	return parse[T](data)
}

// contextName is the context a command uses: the override (the --context flag),
// then <NAME>_CONTEXT, then current_context.
func (t Tool[T]) contextName(f *File[T], override string) string {
	if override != "" {
		return override
	}
	if v := t.getenv("CONTEXT"); v != "" {
		return v
	}
	return f.CurrentContext
}

func notDefined(name string) error {
	return fmt.Errorf("%w: context %q is not defined in the config file", ErrNotConfigured, name)
}

// ActiveContextName returns the name of the context a command would use, "" if
// none is named, and an error if the name is not in the config file. An MCP server
// resolves it once at start and pins it.
func (t Tool[T]) ActiveContextName(override string) (string, error) {
	f, err := t.LoadFile()
	if err != nil {
		return "", err
	}
	name := t.contextName(f, override)
	if _, ok := f.Contexts[name]; name != "" && !ok {
		return "", notDefined(name)
	}
	return name, nil
}

// Load reads the config file, resolves the active context and applies the
// environment over it. It fails if the context ends up without a url.
func (t Tool[T]) Load(override string) (*File[T], *T, error) {
	path, data, err := t.read()
	if err != nil {
		return nil, nil, err
	}
	if data != nil {
		warnIfReadable(path, data)
	}
	f, err := parse[T](data)
	if err != nil {
		return nil, nil, err
	}

	name := t.contextName(f, override)
	var ctx T
	if name != "" {
		// Named but not in the file: it must not fall back to an empty context that
		// the environment then fills in.
		c, ok := f.Contexts[name]
		if !ok {
			return nil, nil, notDefined(name)
		}
		ctx = c
	}
	c := t.Shared(&ctx)

	if err := ValidateTier(c.Permissions); err != nil {
		return nil, nil, fmt.Errorf("context %q: %w", name, err)
	}
	if t.Validate != nil {
		if err := t.Validate(&ctx); err != nil {
			return nil, nil, fmt.Errorf("context %q: %w", name, err)
		}
	}
	if err := t.lowerTier(c, name); err != nil {
		return nil, nil, err
	}
	if err := t.connection(&ctx, name); err != nil {
		return nil, nil, err
	}
	t.settings(c)
	if t.Env != nil {
		t.Env(&ctx)
	}

	if c.DefaultLimit == 0 {
		c.DefaultLimit = 100
	}
	if c.URL == "" && t.DefaultURL != nil {
		c.URL = t.DefaultURL(&ctx)
	}
	if c.URL == "" {
		return nil, nil, fmt.Errorf("%w: no url configured for context %q (set %s or config url field)", ErrNotConfigured, name, t.EnvVar("URL"))
	}
	return f, &ctx, nil
}

// lowerTier applies <NAME>_PERMISSIONS. The environment can lower a tier but never
// raise one: someone who once exported a write tier must not raise a context that
// was written readonly.
func (t Tool[T]) lowerTier(c *Context, name string) error {
	v := t.getenv("PERMISSIONS")
	if v == "" {
		return nil
	}
	if err := ValidateTier(v); err != nil {
		return fmt.Errorf("%s: %w", t.EnvVar("PERMISSIONS"), err)
	}
	cur := normalizeTier(c.Permissions)
	switch {
	case cur == "" || permLevel(normalizeTier(v)) < permLevel(cur):
		c.Permissions = v
	case permLevel(normalizeTier(v)) > permLevel(cur):
		fmt.Fprintf(os.Stderr, "warning: %s=%s is ignored: context %q is %s, and the environment can lower a tier but never raise it\n", t.EnvVar("PERMISSIONS"), v, name, cur)
	}
	return nil
}

// connection applies the addresses and the credentials from the environment, and
// refuses an address that would receive credentials stored for another one.
func (t Tool[T]) connection(ctx *T, name string) error {
	c := t.Shared(ctx)
	fileURL := c.URL
	if v := t.getenv("URL"); v != "" {
		c.URL = v
	}

	storedToken := c.APIToken != ""
	if v := t.getenv("API_TOKEN"); v != "" {
		c.APIToken, storedToken = v, false
	}
	storedSecret := false
	for _, s := range t.Secrets {
		field := s.Field(ctx)
		if v := t.getenv(s.Env); v != "" {
			*field = v
		} else if *field != "" {
			storedSecret = true
		}
	}
	// With a token, the secrets are not what gets sent.
	secretSent := storedSecret && c.APIToken == ""

	if v := t.getenv("URL"); v != "" && (storedToken || secretSent) {
		// A context without a url uses the default one, so its credentials belong there.
		own := fileURL
		if own == "" && t.DefaultURL != nil {
			own = t.DefaultURL(ctx)
		}
		if own != "" && !sameAddress(v, own) {
			return t.refused("URL", name)
		}
	}
	for _, e := range t.LoginEndpoints {
		field := e.Field(ctx)
		v := t.getenv(e.Env)
		if v == "" {
			continue
		}
		own := *field
		if own == "" {
			own = e.Default
		}
		*field = v
		if secretSent && !sameAddress(v, own) {
			return t.refused(e.Env, name)
		}
	}
	return nil
}

func (t Tool[T]) refused(suffix, name string) error {
	hint := t.SecretHint
	if hint == "" {
		hint = t.EnvVar("API_TOKEN")
	}
	v := t.EnvVar(suffix)
	return fmt.Errorf("%w: %s points context %q at another host while its credentials come from the config file, which would send them there; unset %s, or give the credentials for that host in the environment too (%s)",
		ErrNotConfigured, v, name, v, hint)
}

// sameAddress compares two urls, ignoring what does not change where a request
// goes: the case of the scheme and host, an explicit default port and a trailing
// slash. Anything it cannot parse is compared as text.
func sameAddress(a, b string) bool { return canonical(a) == canonical(b) }

func canonical(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.TrimRight(raw, "/")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	switch {
	case u.Scheme == "https":
		u.Host = strings.TrimSuffix(u.Host, ":443")
	case u.Scheme == "http":
		u.Host = strings.TrimSuffix(u.Host, ":80")
	}
	u.Path, u.RawPath = strings.TrimRight(u.Path, "/"), strings.TrimRight(u.RawPath, "/")
	return u.String()
}

// settings applies the rest of the common environment variables.
func (t Tool[T]) settings(c *Context) {
	if b, _ := strconv.ParseBool(t.getenv("INSECURE")); b {
		verify := false
		c.TLSVerify = &verify
	}
	if v := t.getenv("CA_FILE"); v != "" {
		c.CAFile = v
	}
	if b, err := strconv.ParseBool(t.getenv("BEFORE_STATE")); err == nil {
		c.BeforeState = &b
	}
	if v := t.getenv("MODE"); v != "" {
		c.Mode = v
	}
	if n, err := strconv.Atoi(t.getenv("STATE_KEEP")); err == nil && n >= 0 {
		c.StateKeep = &n
	}
	if v := t.getenv("STATE_DIR"); v != "" {
		c.StateDir = v
	}
}

// warnIfReadable warns when a config file that holds a credential can be read by
// other users on the machine.
func warnIfReadable(path string, data []byte) {
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm()&0o077 == 0 {
		return
	}
	for _, key := range []string{"api_token", "password", "client_secret"} {
		if bytes.Contains(data, []byte(key)) {
			fmt.Fprintf(os.Stderr, "warning: %s holds credentials but is readable by other users (mode %04o); run: chmod 600 %s\n", path, fi.Mode().Perm(), path)
			return
		}
	}
}

// WriteCurrentContext saves current_context. It edits only that one value in the
// YAML document, so comments, key order and every other setting stay as they were.
func (t Tool[T]) WriteCurrentContext(name string) error {
	path, data, err := t.read()
	if err != nil {
		return err
	}
	if data == nil {
		return fmt.Errorf("context %q not found in config: there is no config file", name)
	}
	f, err := parse[T](data)
	if err != nil {
		return err
	}
	if _, ok := f.Contexts[name]; !ok {
		return fmt.Errorf("context %q not found in config", name)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parsing config: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return errors.New("the config file is not a YAML mapping")
	}
	root := doc.Content[0]
	set := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "current_context" {
			v := root.Content[i+1]
			v.Kind, v.Tag, v.Value, v.Style = yaml.ScalarNode, "!!str", name, 0
			set = true
		}
	}
	if !set {
		root.Content = append([]*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "current_context"},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: name},
		}, root.Content...)
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return fmt.Errorf("marshalling config: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("writing config: %w", err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
