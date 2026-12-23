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

On Arch Linux, from the [AUR](https://aur.archlinux.org/packages/deploio-cli) (x86_64), for example with
[paru](https://github.com/Morganamilo/paru):

```bash
paru -S deploio-cli
```

The AUR package builds `deploio` from source. Update it with `paru -Syu`.

Optional tools:

- [rclone](https://rclone.org/) (`brew install rclone`), only for backups of economy-tier databases
- `ssh` and `rsync`, only for backups of dedicated databases
- `psql` (`brew install postgresql`) or `mysql` (`brew install mysql`), only for `deploio dbconsole --local`

## Shell Completion

Homebrew and the AUR package set up completion for zsh, bash and fish on their own. With mise, add the line for your
shell to its rc file:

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
  deploio apps basic-auth -a APP          Show if basic auth is on, with its user and password
  deploio apps basic-auth enable -a APP   Ask for a user and password on the app
  deploio apps basic-auth disable -a APP  Open the app to everyone again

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
  deploio services                List all services (databases, key-value stores, OpenSearch, buckets, Cloud VMs)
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
  deploio dbconsole -a APP        Open the database of the app with rails dbconsole, inside the app
  deploio dbconsole -a APP --local  Open the database with psql or mysql on this machine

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

`deploio dbconsole` runs `rails dbconsole` inside the app, like `deploio exec`, so the database is always reachable.
Options after `--` go to `rails dbconsole`, for example `-- --db animals`. With `--local` it runs `psql` or `mysql` on
your machine instead and connects to the `DATABASE_URL` of the app. That works for any app and lets you pipe dumps,
but your machine must reach the database: a dedicated database only accepts connections from its allowed CIDRs
(`deploio pg info NAME` lists them). Options after `--` then go to `psql` or `mysql`.

## Dashboard

`deploio tui` opens a dashboard modeled on the Cockpit.

- Lists: Apps (grouped by project, with state, size, monthly cost and live CPU and memory) and Billing. `/` filters,
  `enter` opens.
- Billing: the monthly price of every app, Cloud VM, database, key-value store, OpenSearch and bucket, with a total per
  group and for the organization. `p` groups by project, `l` by the next project label (both can be on), `d` hides
  the apps and services and leaves the totals. Label groups are ordered by price. The filter also matches labels.
  Prices are estimates from the public price list: an app counts its replicas and worker jobs, a Cloud VM its
  machine type and disks, a bucket the space it uses. Traffic, scheduled jobs and discounts are not counted.
- The Apps list also shows the services of each project: Cloud VMs, buckets, databases, key-value stores and OpenSearch,
  with type, state and monthly cost. A service that one app uses is listed below that app, the others after the
  apps of the project. An app uses a service when its env vars hold the URL of the service. `enter` on a service shows its details, like version, size,
  location, host and, for a bucket, how much it holds. Passwords are never shown. The bucket that holds the
  backups of a shared database is shown with that database, not as a row of its own.
- App page: Overview (resources, Git, hosts with DNS checks, configuration, jobs), Activity, live Logs (`t` type,
  `f` follow, `/` filter, `x` wrap), Metrics and ENV Variables (values hidden until `v`).
- Resources: the Overview shows size, replicas, use and monthly price of the app (`web`) and the size of its
  worker and scheduled jobs. `↑` `↓` pick a row, `s` changes its size and `+` `-` the replicas of `web`, as a
  draft with the new price next to the old one. `enter` applies the draft after asking, `esc` discards it.
- Metrics: what each replica uses now, and charts of the history: memory, CPU, requests per status class,
  response time, worker jobs and the number of restarts. `[` and `]` change the period (1h, 6h, 24h, 3d, 7d,
  30d). The numbers come from the metrics store of Nine, the same login is used.
- ENV Variables: `a` adds a runtime variable and `A` a build variable (type `NAME=value`, or name and value in their
  own fields), `e` changes the value, `d` removes after asking. A runtime change releases the app again, a build
  change builds it again.
- Activity: builds and releases in one timeline, newest first, and what each release changed (new build, size,
  pause, which variables were set or removed). `enter` shows the logs of a build, or the app's logs while a
  release was the current one.
- Actions: `B` retry build, `R` retry release, `P` pause or resume, `S` scale, `Z` size, `H` basic auth on or off,
  `h` basic auth user and password, `u` open URL, `w` open in Cockpit, `y` copy URL, `c` console. Anything that
  changes an app asks first and waits for `y`.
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
deploio dbconsole -a myproject-staging
deploio dbconsole -a myproject-staging --local -- -c 'select count(*) from users'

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
| `dbconsole/` | Opens the database of an app in `psql` or `mysql` on this machine |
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
