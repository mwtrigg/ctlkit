# Changelog

ctlkit is `v0`: the API can change between minor versions. Tools pin an exact version.

## [Unreleased]

- `config`: the config file, the active context, permission tiers and the flag > context mode > default rule, from the
  tools' copies. A tool embeds `Context` (and `Basic`, if it signs in with a username and password) and describes itself
  with a `Tool` value. A world-readable file holding only a `client_secret` is now warned about too.

## [0.1.0] - 2026-12-22

First packages, moved from the tools:

- `sshsig`, `version` and `private` (the file-safety helpers), identical to the copies the tools carry.
- `selfupdate`: the signed, verified self-upgrade (`upgrade`, `--check`, `--keep-old`), from oktactl's copy and its test suite,
  parameterised by `Config{Tool, Repo, Keys, Format, DryRun, Fail}`. Release archives are `<tool>_<version>_<os>_<arch>`, signed
  under the namespace `<tool>-release`. It asks nothing; `--check` or `--dry-run` only looks.
- `output`, the superset of the tools' copies: awxctl's (notes, summary, `--fields`, time zones, terminal-safe text)
  plus falconctl's `Truncated` and amxctl's comma-separated lists in tables. Exit codes 0 to 8 are shared; a
  tool's own codes (9 and up) get their error kind through `ExtraKinds`. `Reset` clears every per-run setting.
