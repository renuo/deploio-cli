---
name: nctl-sync
description: Check what changed in nctl (Nine's CLI) since the code we copied into internal/nctl, and propose what
  deploio should take over. Use when the user asks to resync, update or compare with nctl, or when the Nine API,
  login or logs stop working in deploio.
---

# Resync with nctl

deploio has a copy of parts of [nctl](https://github.com/ninech/nctl) in `internal/nctl`. `internal/nctl/README.md`
says which commit it is from, which files it has and what we changed. This skill finds what is new in nctl and
helps decide what to take over. It does not commit.

## Steps

1. Make sure the working tree is clean (`git status`). If it is not, stop and ask.
2. Read `internal/nctl/README.md` and note the commit.
3. Get nctl into the scratchpad, not into the repository:

   ```bash
   git clone --quiet https://github.com/ninech/nctl.git "$SCRATCH/nctl"
   ```

4. List what changed since our commit, in two groups:

   - **Files we copied.** For each file in the table of `internal/nctl/README.md`:

     ```bash
     git -C "$SCRATCH/nctl" diff --stat <commit> HEAD -- api/client.go internal/kubeconfig/login.go
     ```

   - **Code we rewrote in `internal/deploio`.** These follow nctl commands, so changes there may matter too:

     | deploio | nctl |
     | --- | --- |
     | `auth.go` (login, logout, set-org, whoami, token) | `internal/cmd/auth/` |
     | `changes.go` (retry build/release, pause, scale, size, tags) | `internal/cmd/update/application.go`, `project.go` |
     | `logs.go` | `internal/cmd/logs/` |
     | `exec.go` | `internal/cmd/exec/application.go` |
     | `stats.go` | `internal/cmd/get/application.go` (`-o stats`) |
     | `secrets.go` | `internal/cmd/get/` (`--print-connection-string`, `--print-access-key`) |
     | `resources.go` (list kinds) | `internal/cmd/get/` |

   Also check `git -C "$SCRATCH/nctl" log --oneline <commit>..HEAD` for new features worth having, and the
   `github.com/ninech/apis` version in nctl's `go.mod`.

5. Report to the user, short and in plain words:
   - fixes in copied files (take them over),
   - changes to the API or login that our rewritten code must follow,
   - new nctl features that could be useful in deploio,
   - what can be ignored.

   Ask which ones to take over before changing anything.

6. For each change the user wants:
   - Copied file: copy the new version over ours, rewrite imports
     (`github.com/ninech/nctl/internal/` → `github.com/renuo/deploio-cli/internal/nctl/`,
     `github.com/ninech/nctl/api` → `github.com/renuo/deploio-cli/internal/nctl/api`), then apply our changes listed
     in `internal/nctl/README.md` again. A new file goes in the matching folder and in the README table.
   - Rewritten code: change `internal/deploio`, and the commands or dashboard if the change shows there.
   - Raise `github.com/ninech/apis` and other modules with `go get` when nctl did, then `go mod tidy`.

7. Update the commit and date in `internal/nctl/README.md` once everything is taken over, and add a line to
   `CHANGELOG.md`.
8. Run `bin/fastcheck` and `bin/check`. Then build (`go build -o dist/deploio ./cmd/deploio`) and try read-only
   commands on real data: `apps`, `projects`, `whoami`, `logs -a <app> -n 5`, `apps info -a <app>`. Never run a
   command that changes something (login, logout, org switch, tags, app updates, backups) without asking.
9. Tell the user what changed and what was not tested. Don't commit.
