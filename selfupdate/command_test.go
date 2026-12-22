package selfupdate

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/mwtrigg/ctlkit/output"
)

func runUpgradeCmd(t *testing.T, u *Updater, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "mytool", SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(u.Command())
	root.SetArgs(append([]string{"upgrade"}, args...))
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	err := root.Execute()
	w.Close()
	os.Stdout = old
	return <-done, err
}

func fakeAPI(t *testing.T, tag string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"` + tag + `","assets":[]}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// upgrade asks nothing: it goes straight to the install, and --check or --dry-run only look.
func TestUpgradeAsksNothingAndCheckOrDryRunOnlyLook(t *testing.T) {
	var installed int
	old := installRelease
	installRelease = func(context.Context, *Updater, *githubRelease) error { installed++; return nil }
	defer func() { installRelease = old }()

	dry := false
	u := New(Config{Tool: "mytool", Repo: "o/mytool", APIURL: fakeAPI(t, "v99.0.0"), DryRun: func() bool { return dry }})

	out, err := runUpgradeCmd(t, u, "--check")
	if err != nil || installed != 0 || !strings.Contains(out, `"update_available": true`) {
		t.Fatalf("--check must only look: err=%v installed=%d out=%s", err, installed, out)
	}
	dry = true
	if _, err = runUpgradeCmd(t, New(Config{Tool: "mytool", Repo: "o/mytool", APIURL: u.APIURL, DryRun: func() bool { return true }})); err != nil || installed != 0 {
		t.Fatalf("--dry-run must only look: err=%v installed=%d", err, installed)
	}
	out, err = runUpgradeCmd(t, New(Config{Tool: "mytool", Repo: "o/mytool", APIURL: u.APIURL}))
	if err != nil || installed != 1 || !strings.Contains(out, `"updated": true`) {
		t.Fatalf("a plain upgrade installs without a question: err=%v installed=%d out=%s", err, installed, out)
	}
}

func TestUpgradeFailuresGoThroughTheToolsPrinter(t *testing.T) {
	old := installRelease
	installRelease = func(context.Context, *Updater, *githubRelease) error { return io.ErrUnexpectedEOF }
	defer func() { installRelease = old }()
	var gotMsg string
	var gotCode int
	u := New(Config{Tool: "mytool", Repo: "o/mytool", APIURL: fakeAPI(t, "v99.0.0"),
		Fail: func(_ output.Format, msg string, code int) error { gotMsg, gotCode = msg, code; return io.EOF }})
	if _, err := runUpgradeCmd(t, u); err != io.EOF || !strings.HasPrefix(gotMsg, "upgrade failed: ") || gotCode != output.ExitError {
		t.Fatalf("err=%v msg=%q code=%d", err, gotMsg, gotCode)
	}
}

func TestNoFinalReleaseIsNotAFailure(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	out, err := runUpgradeCmd(t, New(Config{Tool: "mytool", Repo: "o/mytool", APIURL: srv.URL}), "--check")
	if err != nil || !strings.Contains(out, "nothing to upgrade to") {
		t.Fatalf("err=%v out=%s", err, out)
	}
}
