# Contributing

Thanks for looking. This module is the plumbing under several command-line tools, so a change here reaches all of them.

## Build and test

```sh
go vet ./... && go test -race ./...
```

## Ground rules

- **Small and generic.** A package here knows nothing about Zabbix, AWX, Okta or any other service. If a behaviour
  differs per tool, it is a parameter or a hook, not an `if tool == ...`.
- **Contracts stay put.** The JSON envelope, the exit codes 0 to 8 and the error kinds are what agents and skills rely on.
- **Security-sensitive code** (`sshsig`, and later the self-upgrade) keeps its tests, including the tampered and
  downgrade cases, and is changed only with a test that fails first.
- **No internal names.** No hostnames, credentials, ticket keys, agent names or company names in code, tests, docs or
  commit messages.
- **Dependencies** stay few and permissive (MIT, BSD, Apache-2.0). After changing `go.mod`:
  `go run scripts/notices/main.go > THIRD_PARTY_NOTICES.md`. CI fails if it is out of date.

## Releasing (maintainers)

Tag `v0.x.y` on `main`; never move or reuse a tag (retract a bad one in `go.mod` instead). Run
`scripts/check-tools.sh` first: it builds and tests every tool checked out next to this repository against the
working tree.
