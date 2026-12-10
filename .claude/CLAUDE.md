When specifying the `--app` option, we always want to use the format `<project_name>-<app_name>`.
Also autocompletion should generate the suggestions for app names (for example --app) in the format `<project_name>-<app_name>`.
In deploio there's organizations (orgs). each org has many projects. Each project has many applications (app).
When a command is added or removed or modified, the completion (`internal/cli/completion.go`) should also be updated
accordingly and the README as well.

## Code from nctl

deploio talks to the Nine API with code copied from [nctl](https://github.com/ninech/nctl), Nine's own CLI.
We copied only what we need (API client, login, kubeconfig, log client) into `internal/nctl`, and wrote everything
else ourselves. deploio never runs nctl and does not need it installed.

- `internal/nctl/README.md` says which nctl commit the copy is from and what we changed in it.
- Don't edit `internal/nctl` unless there is no other way. Put our code in `internal/deploio` (API calls),
  `internal/cli` (commands) and `internal/tui` (dashboard).
- When copying more from nctl, copy the whole file, rewrite the imports and list it in `internal/nctl/README.md`.
- nctl changes over time (API fields, login, new features). Use the `nctl-sync` skill to see what changed
  upstream and what we should take over.

## Output

All command output goes through `internal/ui`, so it looks the same everywhere:

- Lists: `ui.Table` then `ui.Footer` with counts. Details: `ui.Title`, then `ui.Header` and `ui.Fields` per section.
- Messages: `ui.Success` (done), `ui.Info` (what happens next, dry runs), `ui.Warning` (nothing found),
  `ui.Error` (failures, on stderr).
- Loading: wrap calls in `load(...)` or `ui.Spin(...)`.
- States: `ui.Status`. No raw colors in commands.
- `--dry-run` reads as usual and prints `Dry run: would ...` instead of changing anything.

## Checks

- `bin/fastcheck` (gofmt and go vet) and `bin/check` (tests).
- Tests use the fake API in `internal/deploio/deploiotest`, never the real one.
