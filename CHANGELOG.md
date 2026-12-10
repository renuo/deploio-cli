# Changelog

## Unreleased

- Rewrite in Go. deploio no longer runs nctl: it talks to the Nine API with code copied from nctl, and shares
  the login with it
- Replace the dashboard of `deploio tui` with a new one modeled on the Cockpit, with an Activity timeline of
  builds and releases
- Restyle the output of all commands and show CPU and memory per replica in `apps info`
- Print log lines as time, source and text
- Remove the unused `--org` option and `deploio rtui`
- Add `--group-by LABEL` to `deploio projects`, to group projects by a label, and with `--chf` to show the price
  per label value. Labels are now only listed with `--with-labels`
- Install with `brew install renuo/tap/deploio` or `mise use -g github:renuo/deploio-cli`; releases are built
  with GoReleaser and the gem is no longer published

## 0.4.1 - 2026-11-04

- Remove the duplicate `homepage_uri` gem metadata that made `gem build` warn

## 0.4.0 - 2026-11-04

- Add `mysql` commands, including MySQL database backups ([#5](https://github.com/renuo/deploio-cli/pull/5))
- Add bash completions ([#7](https://github.com/renuo/deploio-cli/pull/7))
- Replace the fork installer with `bin/setup`, so the checkout runs from any directory
  ([#8](https://github.com/renuo/deploio-cli/pull/8))
