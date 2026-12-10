# Code copied from nctl

The files in this folder are copied from [nctl](https://github.com/ninech/nctl), the CLI of Nine.
We took only what deploio needs to talk to the Nine API: the API client, the login and its token store, the
kubeconfig handling and the log client. The nctl commands themselves are not here.

- Repository: https://github.com/ninech/nctl
- Commit: `72906d70ab33ea153ee3e2cfa71dcedaa6b82233` (2026-12-08)
- License: Apache-2.0, see `LICENSE`

## Where the files come from

| Here | In nctl |
| --- | --- |
| `api/` | `api/` |
| `cli/`, `format/`, `kubeconfig/` | `internal/cli/`, `internal/format/`, `internal/kubeconfig/` |

## What we changed

- Import paths point to `github.com/renuo/deploio-cli/internal/nctl/...`.
- `cli/command.go` only keeps `Name` and `LoginCmd`, and `LoginCmd` says `deploio login`.
- Files we do not use are left out, even inside the copied folders. Tests are left out too.

Keep changes here as small as possible, so a resync stays easy. Our own code goes in `internal/deploio`.
