// Package config is the config file and the context a command runs with:
// connection settings, permission tiers, and whether a changing command runs.
//
// A tool embeds Context in its own context type with `yaml:",inline"`, adds its
// own keys, and describes itself with a Tool value.
package config

import (
	"fmt"
	"strings"
)

// Context holds the per-context settings every tool has.
type Context struct {
	URL          string `yaml:"url"`
	APIToken     string `yaml:"api_token"`
	TLSVerify    *bool  `yaml:"tls_verify"` // nil = default true
	CAFile       string `yaml:"ca_file"`
	Proxy        string `yaml:"proxy"`
	DefaultLimit int    `yaml:"default_limit"` // default 100
	// Permissions is readonly, operator or write. Empty means readonly, and then
	// <TOOL>_PERMISSIONS may set it; a tier written here can only be lowered by it.
	Permissions string `yaml:"permissions"`

	// BeforeState controls the before-state file that bulk writes save. nil means
	// the default, which is on. StateDir is where the files go.
	BeforeState *bool  `yaml:"before_state"`
	StateDir    string `yaml:"state_dir"`

	// Mode is what a command that changes things does when neither --apply nor
	// --dry-run is given: empty (the default) and "apply" do it; "dry-run" pins the
	// context to preview. A flag overrides it for one call. An MCP server must not
	// use it to decide that a change runs.
	Mode string `yaml:"mode"`

	// Output is the default output format of this context when neither --output
	// nor <TOOL>_OUTPUT is given. Empty means json.
	Output string `yaml:"output"`

	// StateKeep is how many before-state files to keep; older ones are deleted as
	// new ones are written. nil means DefaultStateKeep; 0 means keep everything.
	StateKeep *int `yaml:"state_keep"`
}

// Basic is the username and password sign-in, for the tools that have one.
// Embed it with `yaml:",inline"`.
type Basic struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// PinnedToPreview reports whether the context is set to preview changes (mode: dry-run).
func (c *Context) PinnedToPreview() bool {
	switch strings.ToLower(strings.TrimSpace(c.Mode)) {
	case "dry-run", "dryrun":
		return true
	}
	return false
}

// EffectiveMode is "dry-run" for a pinned context and "apply" otherwise (the default).
func (c *Context) EffectiveMode() string {
	if c.PinnedToPreview() {
		return "dry-run"
	}
	return "apply"
}

// ResolveApply decides whether a changing command executes. The order is: the
// command line (--dry-run previews, and wins over --apply; --apply runs), then the
// context's mode, then the default, which is to execute.
func (c *Context) ResolveApply(flagApply, flagDryRun bool) bool {
	if flagDryRun {
		return false
	}
	if flagApply {
		return true
	}
	return !c.PinnedToPreview()
}

// ValidateMode rejects anything but "", "dry-run" and "apply".
func (c *Context) ValidateMode() error {
	switch strings.ToLower(strings.TrimSpace(c.Mode)) {
	case "", "dry-run", "dryrun", "apply":
		return nil
	}
	return fmt.Errorf("mode %q is not valid: use dry-run or apply", c.Mode)
}

// DefaultStateKeep is how many before-state files are kept unless configured.
const DefaultStateKeep = 200

// KeepStates is the number of before-state files to keep (0 = all of them).
func (c *Context) KeepStates() int {
	if c.StateKeep == nil || *c.StateKeep < 0 {
		return DefaultStateKeep
	}
	return *c.StateKeep
}

// SaveBeforeState reports whether before-state files should be written.
func (c *Context) SaveBeforeState() bool { return c.BeforeState == nil || *c.BeforeState }

// PermissionError is returned when the context lacks the required permission tier.
type PermissionError struct {
	Required string
	Have     string
}

func (e *PermissionError) Error() string {
	return fmt.Sprintf("permission denied: command requires %q tier, context has %q", e.Required, e.Have)
}

// CheckPermission returns a *PermissionError if the context's tier does not permit
// required. An empty tier means readonly: a connection that was never given a tier
// (credentials from the environment and no config, say) must not be able to change
// anything. A tier that is not one of the three is refused, never granted: a typo
// must not give more access than was meant.
//
// envVar is the variable the message tells the user to set, "" for none; Tool.Check
// fills it in.
func (c *Context) CheckPermission(required, envVar string) error {
	tier := normalizeTier(c.Permissions)
	if tier == "" {
		tier = "readonly"
	}
	have, req := permLevel(tier), permLevel(required)
	if req >= 0 && have >= req {
		return nil
	}
	shown := c.Permissions
	if shown == "" {
		hint := "set permissions: write in the config"
		if envVar != "" {
			hint += " or " + envVar + "=write"
		}
		shown = "readonly (the default: " + hint + ")"
	}
	return &PermissionError{Required: required, Have: shown}
}

func normalizeTier(t string) string { return strings.ToLower(strings.TrimSpace(t)) }

// ValidateTier reports whether t is empty (the default) or a known tier.
func ValidateTier(t string) error {
	n := normalizeTier(t)
	if n == "" || permLevel(n) >= 0 {
		return nil
	}
	return fmt.Errorf("permissions %q is not a known tier (use readonly, operator or write)", t)
}

// permLevel returns the rank of a tier, or -1 for one that is not known.
func permLevel(tier string) int {
	switch tier {
	case "readonly":
		return 0
	case "operator":
		return 1
	case "write":
		return 2
	default:
		return -1
	}
}
