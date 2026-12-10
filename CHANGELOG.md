# Changelog

## 0.5.1 - 2026-12-10

- Install the shell completions with Homebrew on macOS: the binary was run before its quarantine flag was removed

## 0.5.0 - 2026-12-10

- Rewrite in Go. deploio no longer runs nctl: it talks to the Nine API with code copied from nctl, and shares
  the login with it
- Replace the dashboard of `deploio tui` with a new one modeled on the Cockpit, with an Activity timeline of
  builds and releases
- Restyle the output of all commands and show CPU and memory per replica in `apps info`
- Print log lines as time, source and text
- Remove the unused `--org` option and `deploio rtui`
- Add `--group-by LABEL` to `deploio projects`, to group projects by a label, and with `--chf` to show the price
  per label value. Labels are now only listed with `--with-labels`
- Add, edit and remove env variables in the ENV Variables tab of the dashboard (`a`, `A`, `e`, `d`)
- Show the services of each project (buckets, databases, key-value stores, OpenSearch) below its apps in the
  dashboard, with their details on `enter`
- Add a Billing tab to the dashboard with the monthly price of all apps and services, grouped by project (`p`)
  and by project label (`l`). It replaces the Projects and Services tabs
- List Cloud VMs with the services, in `deploio services`, `deploio projects --chf` and the dashboard, with machine
  type, IP, OS, disks and an estimated price
- Line up the prices of the dashboard on the right
- Count the worker jobs of an app in its price, and price buckets by the space they use
- Change the replicas of an app and the size of the app and its worker and scheduled jobs in the Overview tab
  of the dashboard: `+` and `-` for replicas, `s` for the size, with the new price shown before `enter` applies it
- List a service below the app that uses it in the dashboard, and tell shared databases on the same server
  apart in `deploio services --connected-apps`
- Install with `brew install renuo/tap/deploio` or `mise use -g github:renuo/deploio-cli`; releases are built
  with GoReleaser and the gem is no longer published
- Show the history of an app in the Metrics tab of the dashboard, read from the metrics store of Nine: charts for
  memory, CPU, requests per status class, response time and worker jobs, and the restarts. `[` and `]` change the
  period from 1 hour to 30 days
- Turn basic auth of an app on or off with `deploio apps basic-auth enable|disable -a APP`, or with `H` in the
  dashboard. `deploio apps basic-auth -a APP` and `h` in the dashboard show the user and password, and
  `apps info` shows if it is on

## 0.4.1 - 2026-11-04

- Remove the duplicate `homepage_uri` gem metadata that made `gem build` warn

## 0.4.0 - 2026-11-04

- Add `mysql` commands, including MySQL database backups ([#5](https://github.com/renuo/deploio-cli/pull/5))
- Add bash completions ([#7](https://github.com/renuo/deploio-cli/pull/7))
- Replace the fork installer with `bin/setup`, so the checkout runs from any directory
  ([#8](https://github.com/renuo/deploio-cli/pull/8))
