package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/mwtrigg/ctlkit/output"
	"github.com/mwtrigg/ctlkit/version"
)

// Config says which tool is upgrading itself and how it talks to its user.
type Config struct {
	// Tool is the binary name (oktactl). It names the release archives (<tool>_<version>_<os>_<arch>),
	// the signature namespace (<tool>-release) and the User-Agent.
	Tool string
	// Repo is the GitHub repository the releases are published in, "owner/name".
	Repo string
	// Keys are the public keys (ssh-ed25519 lines) a release's checksums.txt may be signed with.
	// Several may be listed so that a key can be rotated.
	Keys []string

	// Format returns the output format of this run (the tool's --output).
	Format func() output.Format
	// DryRun reports whether --dry-run was given: look, change nothing.
	DryRun func() bool
	// Fail prints an error in the tool's usual way and returns the error to exit with.
	Fail func(f output.Format, msg string, code int) error

	// APIURL and DownloadPrefix replace GitHub's release API and download host. They exist for tests.
	APIURL, DownloadPrefix string
}

// Updater is a configured self-upgrade.
type Updater struct {
	Config
	checkOnly bool
	keepOld   bool
}

// New returns an Updater. Format, DryRun and Fail may be nil (JSON, never a dry run, and the error itself).
func New(cfg Config) *Updater {
	if cfg.Format == nil {
		cfg.Format = func() output.Format { return output.FormatJSON }
	}
	if cfg.DryRun == nil {
		cfg.DryRun = func() bool { return false }
	}
	if cfg.Fail == nil {
		cfg.Fail = func(_ output.Format, msg string, _ int) error { return errors.New(msg) }
	}
	return &Updater{Config: cfg}
}

type githubRelease struct {
	TagName string        `json:"tag_name"`
	Assets  []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// errNoRelease means GitHub has no latest (non-prerelease) release for the project.
var errNoRelease = errors.New("no release found")

func (u *Updater) apiURL() string {
	if u.APIURL != "" {
		return u.APIURL
	}
	return "https://api.github.com/repos/" + u.Repo + "/releases/latest"
}

// Command returns the `upgrade` command for the tool's root command.
func (u *Updater) Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Update " + u.Tool + " to the latest release",
		Long: `Installs the latest release over the running binary:

  ` + u.Tool + ` upgrade            # do it
  ` + u.Tool + ` upgrade --check    # only say whether there is a newer release

It asks nothing and needs no --apply: saying "upgrade" is the decision. What makes
that safe is checked every time: the release's checksums must be signed with the
key compiled into this binary, the archive must match them, an older version is
never installed, and the new binary is started once and the old one put back if
it does not run. Sends no credentials.`,
		RunE: func(*cobra.Command, []string) error { return u.run() },
	}
	cmd.Flags().BoolVar(&u.checkOnly, "check", false, "check for updates without installing")
	cmd.Flags().BoolVar(&u.keepOld, "keep-old", false, "keep the previous binary next to the new one as "+u.Tool+".old (otherwise it is removed once the new one has started)")
	return cmd
}

func (u *Updater) run() error {
	outFmt := u.Format()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	current := version.Version
	rel, err := u.latest(ctx)
	if errors.Is(err, errNoRelease) {
		// GitHub's "latest release" ignores prereleases, so with only a release candidate
		// published there is nothing to find. That is not a failure.
		const note = "no final release has been published yet (prereleases are not considered), so there is nothing to upgrade to"
		if outFmt == output.FormatTable {
			fmt.Printf("%s (%s)\n", note, current)
			return nil
		}
		return output.Print(outFmt, []output.Column{{Key: "current_version", Header: "CURRENT"}, {Key: "latest_version", Header: "LATEST"}, {Key: "update_available", Header: "UPDATE_AVAILABLE"}, {Key: "note", Header: "NOTE"}},
			[]map[string]any{{"current_version": current, "latest_version": "", "update_available": false, "note": note}})
	}
	if err != nil {
		return u.Fail(outFmt, "failed to fetch release info: "+err.Error(), output.ExitError)
	}

	latest := rel.TagName
	// an update is a different version that is not older than the one running
	updateAvailable := stripV(current) != stripV(latest) && !olderRelease(current, latest)

	// --dry-run means here what it means everywhere: look, change nothing.
	if u.checkOnly || u.DryRun() || !updateAvailable {
		if outFmt == output.FormatTable {
			if updateAvailable {
				fmt.Printf("update available: %s → %s\n", current, latest)
			} else {
				fmt.Printf("up to date (%s)\n", current)
			}
			return nil
		}
		cols := []output.Column{
			{Key: "current_version", Header: "CURRENT"},
			{Key: "latest_version", Header: "LATEST"},
			{Key: "update_available", Header: "UPDATE_AVAILABLE"},
		}
		row := map[string]any{
			"current_version":  current,
			"latest_version":   latest,
			"update_available": updateAvailable,
		}
		return output.Print(outFmt, cols, []map[string]any{row})
	}

	fmt.Fprintf(os.Stderr, "upgrading %s → %s\n", current, latest)

	if olderRelease(current, latest) {
		return u.Fail(outFmt, fmt.Sprintf("the latest release (%s) is older than the version running (%s); not downgrading", latest, current), output.ExitError)
	}
	fmt.Fprintf(os.Stderr, "downloading and verifying %s...\n", u.archiveName(latest, runtime.GOOS, runtime.GOARCH))
	if err := installRelease(ctx, u, rel); err != nil {
		return u.Fail(outFmt, "upgrade failed: "+err.Error(), output.ExitError)
	}

	if outFmt == output.FormatTable {
		fmt.Printf("upgraded to %s\n", latest)
		return nil
	}
	cols := []output.Column{
		{Key: "current_version", Header: "PREVIOUS"},
		{Key: "latest_version", Header: "INSTALLED"},
		{Key: "updated", Header: "UPDATED"},
	}
	row := map[string]any{
		"current_version": current,
		"latest_version":  latest,
		"updated":         true,
	}
	return output.Print(outFmt, cols, []map[string]any{row})
}

// installRelease installs a release over the running binary (a var so that a test can stand in for the download).
var installRelease = func(ctx context.Context, u *Updater, rel *githubRelease) error { return u.install(ctx, rel) }

func (u *Updater) latest(ctx context.Context) (*githubRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.apiURL(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", u.Tool+"/"+version.Version)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, errNoRelease
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API returned %s", resp.Status)
	}

	var rel githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func downloadAsset(ctx context.Context, ua, url string, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", ua)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download returned %s", resp.Status)
	}

	_, err = io.Copy(w, resp.Body)
	return err
}

func stripV(v string) string {
	return strings.TrimPrefix(v, "v")
}
