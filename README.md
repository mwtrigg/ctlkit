# ctlkit

The shared plumbing of a family of Go command-line tools (awxctl, zbxctl, oktactl and their siblings): the
small parts every one of them needs and that should be written, tested and fixed once.

**Status: early.** The first packages are being moved here from the tools. Until a tool imports a package, its
own copy is the one that runs. The API is `v0` and can change; tools pin an exact version.

## Packages

| Package | What it holds |
|---|---|
| `config` | The config file and the active context: the settings every tool has, permission tiers, environment overrides (which can lower a tier but never raise it), refusing a url from the environment that would receive credentials stored for another host, and the flag > context `mode` > default rule for whether a change runs. A tool embeds `Context` in its own type and describes itself with a `Tool` value. |
| `sshsig` | Verifies SSH signatures (`ssh-keygen -Y sign` output) made with ed25519 keys, standard library only. A tool uses it to check that a release's `checksums.txt` was signed by its release key before trusting the checksums. |
| `version` | The build's version string: set by `-ldflags`, or taken from the module version for `go install module@version`, otherwise `dev`. |
| `private` | `CheckDir` (a state directory must be the user's own and not writable by others) and `WriteFile` (owner-only, replaces what was there, never follows a symlink). |
| `selfupdate` | `<tool> upgrade`: installs the latest GitHub release over the running binary after the checksums verify against the tool's compiled-in release key, the archive matches, the version is not older, and the new binary starts. One `Config` (tool name, repo, keys, and three small hooks for output) per tool. |
| `output` | What a tool prints: flat rows as json, jsonl, table or csv, the `{data, meta}` envelope with notes, summary and truncation, `--fields` projection, time zones, terminal-safe text, and the exit codes 0 to 8 with their error kinds. |

Coming next: the plan and audit flow.

## Using it

```sh
go get github.com/mwtrigg/ctlkit@v0.1.0
```

Pin an exact version. To work on a tool and the kit together, use an uncommitted `go.work` next to both
checkouts; never commit a `replace` directive.

## Rules

- No tool-specific words, hostnames, credentials or internal names, ever: this module is public.
- A change here is checked against every tool that uses it before a tag (`scripts/check-tools.sh`).
- Exit codes 0 to 8 and the JSON envelope are a contract with agents and skills: change them only with a major version.

MIT licensed.
