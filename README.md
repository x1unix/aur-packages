# AUR packages

Each directory under `packages/` is named after its AUR package base and contains
a `PKGBUILD`, its generated `.SRCINFO`, and a `source.json`.

## GitHub setup

Enable **Allow GitHub Actions to create and approve pull requests** under
**Settings → Actions → General → Workflow permissions**. The update workflow
uses GitHub's built-in token and leaves its pull request open for review.
[GitHub Actions repository settings](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/enabling-features-for-your-repository/managing-github-actions-settings-for-a-repository#preventing-github-actions-from-creating-or-approving-pull-requests)

Add these values under **Settings → Secrets and variables → Actions** before
merging the initial package import.

| Name | Kind | Value |
| --- | --- | --- |
| `AUR_SSH_PRIVATE_KEY` | Secret | Complete private key for a dedicated CI SSH key without a passphrase. Add its public key to your AUR account and make sure that account can push to each package. |
| `AUR_SSH_KNOWN_HOSTS` | Variable | Verified OpenSSH `known_hosts` line(s) for `aur.archlinux.org`. Copy them from a trusted configuration or verify the host key fingerprint before adding it. |
| `AUR_GIT_NAME` | Variable | Name to use for AUR commits. |
| `AUR_GIT_EMAIL` | Variable | Email to use for AUR commits. |

To populate `AUR_SSH_KNOWN_HOSTS`, retrieve the Ed25519 host key and check its
fingerprint against the one published on the [AUR homepage](https://aur.archlinux.org/).

```sh
ssh-keyscan -t ed25519 aur.archlinux.org > aur_known_hosts
ssh-keygen -lf aur_known_hosts
```

Once the fingerprints match, paste the full line from `aur_known_hosts` into
the GitHub variable. Repeat this check if AUR rotates its key.

The default AUR Git URL uses the SSH login `aur`. The registered SSH key
identifies your AUR account. [AUR submission guidelines](https://wiki.archlinux.org/title/AUR_submission_guidelines#Authentication)

## Add a package

Copy the PKGBUILD and any local sources, patches, or install scripts into
`packages/<pkgbase>/`, then run `makepkg --printsrcinfo > .SRCINFO` in that
directory. Add a `source.json` with the matching AUR package name and an
upstream definition.

```json
{
  "aur_package": "codex-acp",
  "npm": {
    "package": "@agentclientprotocol/codex-acp"
  }
}
```

Choose exactly one upstream key in each file.

| Upstream key | Fields | Version selection |
| --- | --- | --- |
| `npm` | `package` | npm's `latest` dist-tag, including scoped packages |
| `github_release` | `repository`, optional `tag_pattern` | The latest published GitHub release, excluding drafts and prereleases |
| `github_tag` | `repository`, optional `tag_pattern` | The highest matching tag by Arch's `vercmp` |

Set `repository` to `owner/name`. GitHub tags default to numeric versions such
as `v1.2.3` or `1.2.3`. For other formats, use an anchored Go regular
expression with a single capture for the package version. For a date tag such
as `release-20261215`, use `^release-([0-9]{8})$`. Arch's `vercmp` orders the
captured versions, including date-based versions.

Use one literal top-level assignment each for `pkgver` and `pkgrel`. The
updater accepts versions that start with a digit and contain only ASCII
letters, digits, dots, underscores, and plus signs. Point each source at a
versioned artifact derived from `${pkgver}`. A release recipe can use
`source_x86_64` and `source_aarch64` for separate assets. A tag recipe can
use an archive URL or a Git source pinned to a tag.

## Workflows

**Check upstream releases** runs daily at 06:23 UTC and can be started manually
from `main`. The Go updater compares versions with `vercmp`, resets
`pkgrel` to `1` on bumps, downloads the recipe's sources in a fresh cache,
runs `updpkgsums`, and regenerates `.SRCINFO` with `makepkg`. Successful runs
maintain a single pull request for the current batch of bumps. If any package
check fails, the run reports the package and skips PR creation or refresh.

**Publish packages to AUR** runs after a push to `main` touches `packages/`,
including merges. It selects packages across the whole push and publishes their
current `main` contents to each AUR remote's `master` branch. The workflow
serializes runs and skips commits when the remote already matches. To retry or
publish specific packages, dispatch the workflow from `main` with a
comma- or space-separated list of package basenames.

Publishing copies tracked package files except `source.json`. Automatic
publishes carry through tracked file deletions from the triggering push.
Standalone manual publishes only copy the files currently tracked. Files
maintained separately on AUR stay in place, and removing a package directory
from GitHub leaves its AUR repository intact.

## Local use

Run from the repository root. Updating requires an Arch environment with
`pacman`, `pacman-contrib`, Git, and Go. The updater uses `GH_TOKEN` when set
for authenticated GitHub API requests.

```sh
go run ./cmd/aur-packages update
go run ./cmd/aur-packages publish --packages codex-acp --dry-run
go run ./cmd/aur-packages publish --packages codex-acp
go test ./...
```

The publisher builds the remote URL from `ssh://aur@aur.archlinux.org/%s.git`,
replacing `%s` with `aur_package`. Set `AUR_GIT_URL_TEMPLATE` to override it
locally or define it as a GitHub Actions repository variable. An override must
include exactly one `%s` placeholder.

The publisher uses your normal Git commit identity and SSH configuration when
run locally. Its dry run lists package names and AUR remotes without connecting.
