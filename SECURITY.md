# Security policy

Please report security problems privately, using GitHub's **Report a vulnerability** button on this repository's
Security tab. Do not open a public issue for a security problem.

## What matters most here

- `sshsig` accepting a signature it should not (the tools rely on it to trust a release).
- `private.WriteFile` or `private.CheckDir` weakening what they promise.
- `output` printing control characters or bidirectional text unescaped into a terminal.
