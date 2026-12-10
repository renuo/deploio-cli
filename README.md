# deploio-cli

A CLI for [Deploio](https://www.deplo.io/) with simple commands and a dashboard.

It talks to the Nine API directly. It does not need [`nctl`](https://github.com/ninech/nctl), but it shares the login
with it: both use the same kubeconfig.

## Installation

With [Homebrew](https://brew.sh) (macOS and Linux):

```bash
brew install renuo/tap/deploio
```

With [mise](https://mise.jdx.dev):

```bash
mise use -g github:renuo/deploio-cli
```

Both install a single `deploio` binary from the [GitHub releases](https://github.com/renuo/deploio-cli/releases).
Update with `brew upgrade deploio` or `mise up`. You don't need Go or nctl.

Optional tools:

- [rclone](https://rclone.org/) (`brew install rclone`), only for backups of economy-tier databases
- `ssh` and `rsync`, only for backups of dedicated databases

## Shell Completion

Homebrew sets up completion for zsh, bash and fish on its own. With mise, add the line for your shell to its rc file:

```bash
# ~/.zshrc
eval "$(deploio completion)"

# ~/.bashrc
eval "$(deploio completion --shell bash)"

# ~/.config/fish/config.fish
deploio completion --shell fish | source
```

Commands, options, apps (`--app <TAB>`), projects, organizations and databases are completed. Apps and databases are
suggested as `<project>-<app>`.

## Configuration

### App naming convention

Apps are referenced as `<project>-<app>`, where:
- `project` is your Deploio project name without the organization (e.g., `deploio-landing-page`)
- `app` is the app name (e.g., `develop`, `production`)

Example: `deploio-landing-page-develop`

### Automatic app detection

Without `--app`, the app is found by matching the git remote of the current directory:

```bash
cd ~/projects/deploio-landing-page
deploio logs --tail
```

If more than one app matches (e.g., develop and production), you are asked to pick one with `--app`.

### Cache

The app list (without env vars), the organizations and the prices are cached in the user cache directory
(`~/Library/Caches/deploio` on macOS). The cache is dropped when the login changes. Set `DEPLOIO_NO_CACHE=1` to turn
it off.

## Usage

```
AUTHENTICATION
  deploio login                   Log in to Deploio in the browser
  deploio logout                  Log out
  deploio whoami                  Show the current account and organization
  deploio auth login|logout|whoami  Same as above

ORGANIZATIONS
  deploio orgs                    List organizations
  deploio orgs set ORG            Switch to another organization

APPS
  deploio apps                    List all apps
  deploio apps -p PROJECT         List apps in a project
  deploio apps --chf              Show the estimated monthly price (CHF) of each app
  deploio apps info -a APP        Show app details, with CPU and memory of each replica

PROJECTS
  deploio projects                List all projects
  deploio projects --chf          Show the estimated monthly price (CHF) of each project
  deploio projects --tag TAG      List projects with a tag
  deploio projects --with-labels  List projects with their labels
  deploio projects --group-by LABEL        Group projects by the value of a label
  deploio projects --group-by LABEL --chf  Show the estimated monthly price (CHF) per label value
  deploio projects tag PROJECT TAG...    Add tags to a project
  deploio projects untag PROJECT TAG...  Remove tags from a project

BUILDS
  deploio builds list             List all builds
  deploio builds list -a APP      List the builds of an app
  deploio builds logs BUILD       Show the logs of a build
  deploio builds logs -a APP      Show the logs of the builds of an app

SERVICES
  deploio services                List all services
  deploio services -p PROJECT     List the services of a project
  deploio services -p PROJECT --url             Show connection URLs
  deploio services -p PROJECT --connected-apps  Show which apps use each service
  deploio services --chf          Show the estimated monthly price (CHF) of each service

POSTGRESQL (pg) AND MYSQL (mysql)
  deploio pg                      List all PostgreSQL databases
  deploio pg info NAME            Show database details
  deploio pg backups list NAME    List backups
  deploio pg backups download NAME  Download the latest backup
  deploio pg backups capture NAME   Capture a new backup

LOGS AND COMMANDS
  deploio logs -a APP             Show recent logs
  deploio logs -a APP --tail      Stream logs
  deploio logs -a APP -n 200      Show the last 200 lines
  deploio exec -a APP -- CMD      Run a command in the app (alias: run)

DASHBOARD
  deploio tui                     Open the dashboard

OTHER
  deploio completion [zsh|bash|fish]  Print the completion script
  deploio version                 Show the version

FLAGS
  -a, --app APP                   App in <project>-<app> format
  --json                          Output as JSON (lists, info and whoami)
  --dry-run                       Show what would change without changing it
  --no-color                      Disable colored output
```

Lists show a summary line with counts, details are split in sections, and states get a colored dot. Piped output has
no color and no spinner.

## Dashboard

`deploio tui` opens a dashboard modeled on the Cockpit.

- Lists: Apps (grouped by project, with state, size, monthly cost and live CPU and memory), Projects, Services and
  Builds. `/` filters, `enter` opens.
- App page: Overview (Git, hosts with DNS checks, configuration, jobs), Activity, live Logs (`t` type,
  `f` follow, `/` filter, `x` wrap), Metrics per replica and Variables (values hidden until `v`).
- Activity: builds and releases in one timeline, newest first, and what each release changed (new build, size,
  pause, which variables were set or removed). `enter` shows the logs of a build, or the app's logs while a
  release was the current one.
- Actions: `B` retry build, `R` retry release, `P` pause or resume, `S` scale, `Z` size, `u` open URL,
  `w` open in Cockpit, `y` copy URL, `c` console. Anything that changes an app asks first and waits for `y`.
- `o` switches the organization. `:` or `ctrl+k` opens a command palette with every action and every app.
  `?` lists the keys.

## Examples

```bash
deploio login
deploio whoami

deploio apps --chf
deploio apps info -a myproject-staging

deploio projects --chf
deploio projects tag myproject internal team=web
deploio projects --tag internal
deploio projects untag myproject internal
deploio projects --with-labels
deploio projects --group-by team
deploio projects --group-by team --chf

deploio services -p myproject --url --connected-apps

deploio logs -a myproject-staging --tail
deploio exec -a myproject-staging -- rails console

deploio pg backups download myproject-main
```

Prices (`--chf`) come from the Nine calculator API and are cached for 24 hours.

## Development

The code is in `internal/`:

| Folder | What it is |
| --- | --- |
| `cli/` | The commands, built with [Cobra](https://github.com/spf13/cobra) |
| `tui/` | The dashboard, built with the [Charm](https://charm.sh) libraries |
| `deploio/` | Reads and changes Deploio resources through the Nine API |
| `ui/` | Shared output: tables, details, messages, spinner |
| `nctl/` | Code copied from nctl: API client, login, kubeconfig, log client |
| `backup/`, `rclone/`, `prices/`, `cache/`, `resolve/` | Backups, prices, caching and name lookups |

```bash
bin/fastcheck   # gofmt and go vet
bin/check       # tests
go build -o dist/deploio ./cmd/deploio
```

Tests run against a fake API (`internal/deploio/deploiotest`), never the real one.

### Code from nctl

`internal/nctl` holds the parts of nctl we need, copied from a known commit. `internal/nctl/README.md` says which
commit and what we changed. To see what changed in nctl since then and what is worth taking over, use the Claude
skill `nctl-sync`. The copied code is licensed under Apache-2.0, see `internal/nctl/LICENSE`.

### Run from source

You need Go 1.27+ (older Go versions download the right toolchain on their own).

```bash
git clone https://github.com/renuo/deploio-cli.git
cd deploio-cli
bin/setup
```

`bin/setup` builds `deploio` into `~/.local/bin` (change it with `INSTALL_DIR`) and adds `depl` as a short name.

### Release

1. Set the version in `internal/version/version.go` and add a `## <version>` section to `CHANGELOG.md`.
2. Commit, then tag and push: `git tag 1.2.3 && git push origin main 1.2.3`.

Semaphore runs the checks, then [GoReleaser](https://goreleaser.com) (`.goreleaser.yaml`) builds the binaries for macOS
and Linux, creates the GitHub release and updates the cask in [renuo/homebrew-tap](https://github.com/renuo/homebrew-tap).
mise picks up the new release on its own. Try the build locally with `goreleaser release --snapshot --clean`.

## License

MIT, see `LICENSE`.

## Copyright

Renuo AG
