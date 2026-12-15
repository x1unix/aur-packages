# Repository Guide

This repository manages Arch Linux AUR packages under `packages/` with a Go CLI (`cmd/aur-packages`) and GitHub Actions workflows for upstream version bumps and AUR publishing.

## Layout

- `packages/<pkgbase>/` — one directory per AUR package base containing `PKGBUILD`, its generated `.SRCINFO`, `source.json`, and any local sources, patches, or install scripts.
- `cmd/aur-packages/` and `internal/aur/` — Go CLI implementing `update` and `publish`.
- `.github/workflows/update.yml` and `.github/scripts/update-in-arch.sh` — daily/manual upstream version check and PR creation inside `archlinux:base-devel`.
- `.github/workflows/publish.yml` — publishes changed packages from `main` to their AUR `master` branches.

## Adding a Package

1. Copy `PKGBUILD` and any local sources, patches, or install scripts into `packages/<pkgbase>/`. Do not copy AUR-only helper files (such as `Makefile` or `.gitignore`) unless they should be managed here.
2. Run `makepkg --printsrcinfo > .SRCINFO` in `packages/<pkgbase>/`.
3. Add `packages/<pkgbase>/source.json` with `aur_package` matching the directory name and **exactly one** upstream key:

```json
{
  "aur_package": "codex-acp",
  "npm": {
    "package": "@agentclientprotocol/codex-acp"
  }
}
```

| Upstream key | Fields | Version selection |
| --- | --- | --- |
| `npm` | `package` | npm's `latest` dist-tag, including scoped packages |
| `github_release` | `repository`, optional `tag_pattern` | Latest published GitHub release, excluding drafts and prereleases |
| `github_tag` | `repository`, optional `tag_pattern` | Highest matching tag by Arch's `vercmp` |

### Upstream and `PKGBUILD` Rules

- Set `repository` to `owner/name`.
- GitHub tags default to numeric versions such as `v1.2.3` or `1.2.3`. For other formats, provide an anchored Go regular expression in `tag_pattern` with a single capture group for the package version (for example, `^release-([0-9]{8})$`). Arch's `vercmp` orders captured versions.
- Use one literal top-level assignment each for `pkgver` and `pkgrel` in `PKGBUILD`.
- Accepted `pkgver` values must start with a digit and contain only ASCII letters, digits, dots, underscores, and plus signs (`^[0-9][A-Za-z0-9._+]*$`).
- Derive each source URL or pinned Git tag from `${pkgver}`. Release recipes may use architecture-specific arrays such as `source_x86_64` and `source_aarch64`.

## Workflows

- **Check upstream releases** (`.github/workflows/update.yml`): runs daily at `06:23 UTC` and on manual `workflow_dispatch` from `main`. Compares versions with `vercmp`, resets `pkgrel` to `1` on bumps, downloads sources in a fresh `SRCDEST`, runs `updpkgsums`, regenerates `.SRCINFO` with `makepkg --printsrcinfo`, and maintains a single PR (`automation/pkgbuild-updates`). If any package check fails, the run fails and skips PR creation/refresh.
- **Publish packages to AUR** (`.github/workflows/publish.yml`): runs on pushes to `main` touching `packages/**` (serialized via `concurrency`) or on manual `workflow_dispatch` with a comma- or space-separated list of package basenames.
  - Publishes current `main` contents for changed packages to each AUR remote's `master` branch and skips commits when the remote already matches.
  - Copies tracked package files except `source.json`.
  - Automatic publishes propagate tracked file deletions from the triggering push; standalone manual publishes only copy currently tracked files.
  - Files maintained separately on AUR stay in place, and removing a package directory from GitHub leaves its AUR repository intact.

## Local Development

Run commands from the repository root. Updating requires an Arch environment with `pacman`, `pacman-contrib` (`updpkgsums`), `git`, and `go`. Set `GH_TOKEN` for authenticated GitHub API requests.

```sh
go test ./...
go run ./cmd/aur-packages update
go run ./cmd/aur-packages publish --packages codex-acp --dry-run
go run ./cmd/aur-packages publish --packages codex-acp
```

- The publisher builds the remote URL from `ssh://aur@aur.archlinux.org/%s.git`, replacing `%s` with `aur_package`.
- Override the URL locally with `AUR_GIT_URL_TEMPLATE` (must contain exactly one `%s` placeholder).
- Local `publish` uses your normal Git identity and SSH config; `--dry-run` prints package names and AUR remotes without connecting.
