package config

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
)

type testContext struct {
	Context `yaml:",inline"`
	Basic   `yaml:",inline"`
	Region  string `yaml:"region"`
}

var tool = Tool[testContext]{
	Name:   "exctl",
	Shared: func(c *testContext) *Context { return &c.Context },
	Secrets: []Secret[testContext]{
		{Env: "PASSWORD", Field: func(c *testContext) *string { return &c.Password }},
	},
	Validate: func(c *testContext) error {
		if c.Region == "bad" {
			return errors.New("region is not valid")
		}
		return nil
	},
	Env: func(c *testContext) {
		if v := os.Getenv("EXCTL_REGION"); v != "" {
			c.Region = v
		}
	},
}

// setup puts a config file ("" for none) under a throwaway HOME and clears the environment.
func setup(t *testing.T, yaml string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, k := range []string{"CONTEXT", "URL", "API_TOKEN", "PASSWORD", "PERMISSIONS", "INSECURE", "CA_FILE",
		"BEFORE_STATE", "MODE", "STATE_KEEP", "STATE_DIR", "REGION", "LOGIN_URL"} {
		t.Setenv("EXCTL_"+k, "")
	}
	path, err := tool.Path()
	if err != nil {
		t.Fatal(err)
	}
	if yaml != "" {
		if err := os.MkdirAll(path[:strings.LastIndexAny(path, `/\`)], 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

const base = `current_context: lab
contexts:
  lab:
    url: https://lab.example.com
    api_token: t
    permissions: readonly
    region: one
  basic:
    url: https://basic.example.com
    username: u
    password: p
`

func TestLoadReadsFileAndAppliesEnvironment(t *testing.T) {
	setup(t, base)
	_, c, err := tool.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if c.URL != "https://lab.example.com" || c.Region != "one" || c.DefaultLimit != 100 {
		t.Fatalf("file not read: %+v", c)
	}
	for k, v := range map[string]string{"INSECURE": "1", "CA_FILE": "/ca", "BEFORE_STATE": "false",
		"MODE": "dry-run", "STATE_KEEP": "0", "STATE_DIR": "/state", "REGION": "two", "CONTEXT": "basic"} {
		t.Setenv("EXCTL_"+k, v)
	}
	_, c, err = tool.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if c.Username != "u" || *c.TLSVerify || c.CAFile != "/ca" || c.SaveBeforeState() || !c.PinnedToPreview() ||
		c.KeepStates() != 0 || c.StateDir != "/state" || c.Region != "two" {
		t.Fatalf("environment not applied: %+v", c)
	}
	if _, c, err = tool.Load("lab"); err != nil || c.APIToken != "t" {
		t.Fatalf("the flag must win over EXCTL_CONTEXT: %v", err)
	}
}

func TestLoadFailsClosed(t *testing.T) {
	cases := map[string]struct{ file, context, want string }{
		"unknown context": {base, "nosuch", "not defined"},
		"misspelt tier":   {"current_context: a\ncontexts:\n  a:\n    url: http://a\n    permissions: read-only\n", "", "not a known tier"},
		"misspelt key":    {"contexts:\n  a:\n    permisions: readonly\n", "", "permisions"},
		"tool validation": {"current_context: a\ncontexts:\n  a:\n    url: http://a\n    region: bad\n", "", "region is not valid"},
		"no url":          {"", "", "EXCTL_URL"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			setup(t, tc.file)
			if _, _, err := tool.Load(tc.context); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestEnvironmentLowersATierButNeverRaisesIt(t *testing.T) {
	setup(t, base)
	t.Setenv("EXCTL_PERMISSIONS", "write")
	_, c, err := tool.Load("lab")
	if err != nil || tool.Check(c, "write") == nil {
		t.Fatalf("readonly was raised: %v", err)
	}
	// No tier in the file: the environment sets it.
	if _, c, err = tool.Load("basic"); err != nil || tool.Check(c, "write") != nil {
		t.Fatalf("an unset tier takes the environment's: %v", err)
	}
	t.Setenv("EXCTL_PERMISSIONS", "admin")
	if _, _, err = tool.Load("basic"); err == nil {
		t.Fatal("an unknown tier in the environment must be refused")
	}
}

func TestURLFromEnvironmentDoesNotReceiveStoredCredentials(t *testing.T) {
	const other = "https://other.example.com"
	cases := []struct {
		name, context, url string
		env                map[string]string
		refused            bool
	}{
		{"stored token", "lab", other, nil, true},
		{"token from the environment too", "lab", other, map[string]string{"API_TOKEN": "x"}, false},
		{"same host with a slash", "lab", "https://lab.example.com/", nil, false},
		{"stored password", "basic", other, nil, true},
		{"password from the environment too", "basic", other, map[string]string{"PASSWORD": "x"}, false},
		{"stored password unused beside a token", "basic", other, map[string]string{"API_TOKEN": "x"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, base)
			t.Setenv("EXCTL_URL", tc.url)
			for k, v := range tc.env {
				t.Setenv("EXCTL_"+k, v)
			}
			_, _, err := tool.Load(tc.context)
			if tc.refused != errors.Is(err, ErrNotConfigured) || (!tc.refused && err != nil) {
				t.Fatalf("refused=%v, got %v", tc.refused, err)
			}
		})
	}
}

func TestDefaultURL(t *testing.T) {
	setup(t, "")
	t.Setenv("EXCTL_API_TOKEN", "x")
	d := tool
	d.DefaultURL = func(*testContext) string { return "https://default.example.com" }
	if _, c, err := d.Load(""); err != nil || c.URL != "https://default.example.com" {
		t.Fatalf("default url: %v", err)
	}
}

func TestPrecedenceOfFlagsAndMode(t *testing.T) {
	for _, tc := range []struct {
		mode              string
		apply, dry, wants bool
	}{
		{"", false, false, true},
		{"", false, true, false},
		{"", true, true, false},
		{"apply", false, false, true},
		{"dry-run", false, false, false},
		{" DryRun ", false, false, false},
		{"dry-run", true, false, true},
		{"dry-run", true, true, false},
	} {
		c := Context{Mode: tc.mode}
		if got := c.ResolveApply(tc.apply, tc.dry); got != tc.wants {
			t.Errorf("mode %q apply=%v dry=%v: got %v", tc.mode, tc.apply, tc.dry, got)
		}
	}
	if (&Context{Mode: "nope"}).ValidateMode() == nil {
		t.Error("an unknown mode must be rejected")
	}
}

func TestCheckPermission(t *testing.T) {
	for _, tc := range []struct {
		tier, need string
		ok         bool
	}{
		{"write", "write", true}, {"write", "readonly", true}, {"operator", "operator", true},
		{"operator", "write", false}, {"readonly", "operator", false}, {"", "readonly", true},
		{"", "operator", false}, {"superadmin", "write", false}, {"read-only", "readonly", false},
		{" Operator ", "operator", true}, {"write", "nosuch", false},
	} {
		err := (&Context{Permissions: tc.tier}).CheckPermission(tc.need, "")
		var pe *PermissionError
		if (err == nil) != tc.ok || (!tc.ok && !errors.As(err, &pe)) {
			t.Errorf("tier %q need %q: %v", tc.tier, tc.need, err)
		}
	}
}

func TestWriteCurrentContextKeepsTheRest(t *testing.T) {
	path := setup(t, "# mine\n"+base)
	if err := tool.WriteCurrentContext("nosuch"); err == nil {
		t.Fatal("an unknown context must not be written")
	}
	if err := tool.WriteCurrentContext("basic"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "# mine") || !strings.Contains(string(data), "current_context: basic") {
		t.Fatalf("got:\n%s", data)
	}
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	if name, err := tool.ActiveContextName(""); err != nil || name != "basic" {
		t.Fatalf("%q %v", name, err)
	}
}

func TestContextOnTheDefaultURLKeepsItsCredentials(t *testing.T) {
	d := tool
	d.DefaultURL = func(*testContext) string { return "https://default.example.com" }
	const file = "current_context: a\ncontexts:\n  a:\n    api_token: t\n"
	setup(t, file)
	t.Setenv("EXCTL_URL", "https://other.example.com")
	if _, _, err := d.Load(""); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("the stored token would go to another host: %v", err)
	}
	t.Setenv("EXCTL_URL", "HTTPS://Default.example.com:443/")
	if _, _, err := d.Load(""); err != nil {
		t.Fatalf("the same address: %v", err)
	}
}

func TestSameAddress(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"https://a.example", "HTTPS://A.Example:443/", true},
		{"http://a.example:80", "http://a.example", true},
		{"https://a.example/api/", "https://a.example/api", true},
		{"https://a.example", "http://a.example", false},
		{"https://a.example", "https://a.example:8443", false},
		{"https://a.example:80", "https://a.example", false},
		{"https://a.example", "https://a.example.other.example", false},
		{"https://a.example", "https://a.example@other.example", false},
		{"https://a.example/one", "https://a.example/One", false},
		{"a.example", "other.example", false},
	} {
		if got := sameAddress(tc.a, tc.b); got != tc.same {
			t.Errorf("%q and %q: got %v", tc.a, tc.b, got)
		}
	}
}

func TestLoginEndpointDoesNotReceiveStoredSecrets(t *testing.T) {
	d := tool
	d.LoginEndpoints = []Endpoint[testContext]{{Env: "LOGIN_URL", Default: "https://login.example.com",
		Field: func(c *testContext) *string { return &c.Region }}}
	for _, tc := range []struct {
		name, login string
		env         map[string]string
		context     string
		refused     bool
	}{
		{"stored password", "https://other.example.com", nil, "basic", true},
		{"the default itself", "https://login.example.com/", nil, "basic", false},
		{"password from the environment", "https://other.example.com", map[string]string{"PASSWORD": "x"}, "basic", false},
		{"a token is used instead", "https://other.example.com", nil, "lab", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, base)
			t.Setenv("EXCTL_LOGIN_URL", tc.login)
			for k, v := range tc.env {
				t.Setenv("EXCTL_"+k, v)
			}
			_, c, err := d.Load(tc.context)
			if tc.refused != errors.Is(err, ErrNotConfigured) || (!tc.refused && err != nil) {
				t.Fatalf("refused=%v, got %v", tc.refused, err)
			}
			if err == nil && c.Region != tc.login {
				t.Fatalf("the override was not applied: %q", c.Region)
			}
		})
	}
}
