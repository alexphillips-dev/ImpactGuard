# Build and verify the Unraid 7 package

ImpactGuard ships an amd64 Linux Go binary plus a native WebGUI adapter. Stable and dev packages target Unraid 7.2.9 and later stable releases in the 7.2, 7.3, and 7.4 series. Source review and disposable package tests establish the recorded compatibility evidence. Installation and browser behavior on a running Unraid system require an authorized tester.

## Publish a stable release

1. Verify the remote `main` and `dev` tips and the full change range. Prepare the candidate from the reviewed `dev` commit. Resolve the next version with `bash scripts/build-unraid.sh --stable --output "$work" --dry-run` in an empty staging directory. Write `docs/releases/<version>.md` with the title `# ImpactGuard <version> stable release` and add its top-level entry to `CHANGELOG.md`.
2. Run the functional, browser, native and isolated installer tests. Build with `bash scripts/build-unraid.sh --stable --output "$work"`. This regenerates the manifest, archive and checksum for the `main` channel. Verify those staged bytes with `bash scripts/test-unraid-package.sh --channel main --allow-unsigned --scan-vulnerabilities "$work"`.
3. Commit the verified files and qualify the exact candidate in the repository's **core checks** workflow using a `release/` branch. The stable job verifies the committed manifest and payload, rebuilds the packaged binary independently, and scans both source and binary. Fast-forward `main` to the qualified commit when CI passes.
4. Verify `bash scripts/verify-dev-publication.sh --channel main --allow-unsigned`, then publish the GitHub release at tag `v<version>` with the curated notes, `impactguard.plg`, versioned archive and checksum. Verify the public release assets and tag against the qualified checkout.
5. Synchronize `main` into `dev` while retaining the dev updater manifest and validating its payload. Fetch both channels and verify local and remote alignment. Update release documentation and the wiki to point to the stable installer.

For the public installers and channel switching instructions, see [Installation, update, and removal](#installation-update-and-removal).

## Publish a dev preview

Run from the `dev` branch in GNU/Linux or WSL with Go, GNU tar, xz, Python 3.11 or later, and coreutils. Changes to the shipped plugin, installer, or manifest get a new Unraid version. Documentation-only and test-only changes can use a source push with the existing package.

1. Run `bash scripts/build-unraid.sh --dev --dry-run` to get the next `YYYY.MM.DD.NN` version. The builder uses the UTC date and increments the highest same-day manifest or archive number. A new UTC day starts at `.01`.
2. Write `docs/releases/<version>.md` with the first line `# ImpactGuard <version> dev preview`, then describe the changes users will see and any upgrade steps. Add the same version and a link to those notes at the top of `CHANGELOG.md`. The build puts the curated notes in the manifest's `<CHANGES>` block, followed by recent archived release notes within its size limit.
3. Run the applicable source checks, build the preview, and verify the generated manifest, archive, and checksum.

   ```sh
   bash scripts/check.sh
   bash scripts/smoke.sh
   bash scripts/build-unraid.sh --dev
   bash scripts/test-unraid-package.sh --allow-unsigned
   ```

4. Stage the reviewed source and notes with `impactguard.plg`, `archive/impactguard-<version>-x86_64-1.txz`, and its `.sha256` sidecar. Check the staged diff, then commit and push the package and its source together.

   ```sh
   git diff --cached --check
   git commit --no-verify -m "Publish ImpactGuard dev YYYY.MM.DD.NN"
   git push --no-verify origin dev
   ```

5. Verify the public manifest, package, and checksum at the exact pushed commit. Fetch `origin/dev` once to confirm `0 0` alignment. Dev publication ends with these checks and skips hosted CI monitoring.

   ```sh
   bash scripts/verify-dev-publication.sh "$(git rev-parse HEAD)" --allow-unsigned
   git fetch origin dev
   git rev-list --left-right --count HEAD...origin/dev
   ```

The `--dev` and `--stable` options build checksum-backed packages for the stock Unraid updater. Use `--unsigned --output /path/to/disposable-directory` with an explicit `--version` for a local compatibility fixture. A checksum-backed build cannot replace signed output, and a host with an enrolled release key requires a signed package. The builder and verifier use pinned Go 1.26.12. The verifier's `--scan-vulnerabilities` option scans the command's source and the exact extracted executable after byte verification.

The package publishes the native pages and PHP bridge to `/usr/local/emhttp/plugins/impactguard/` and the browser CSS, JavaScript, and navigation SVG to the package-version directory under `assets/`. The Go executable, browser document, version marker, and license are installed under `/usr/local/libexec/impactguard/`. Graph snapshots remain outside the WebGUI document root. The package starts a local inventory watcher with no listening socket.

### Analysis worker activation

Before starting the watcher, the installer checks that the executable is a regular, single-link `root:root` file with mode `0755` and that its parent directories are root-owned, ordinary directories without group or other write access. The installer leaves shared directory permissions unchanged. It runs `web-worker-check` with an empty health request. A failed probe triggers the existing activation failure and rollback handling.

Linux starts the analysis child through `/proc/self/exe`, so a private parent directory does not prevent re-execution. The child verifies UID and GID 65534 and an empty supplementary group list before processing the input. The installer probe uses the same launcher without opening the current inventory. It depends on working procfs and permission to execute the binary as the child.

After verifying a test package, run `sudo bash scripts/test-unraid-web-worker.sh /path/to/package` on an isolated Linux test machine with mount namespaces. The test mounts private temporary filesystems over the installation and runtime locations in its own namespace. It exercises a private parent directory, denied execution, recovery and a malformed snapshot.

## Build an independently signed release

Signed builds require OpenSSL 3 and a local Ed25519 private key available only to the signer. Use a dedicated output directory for a signed candidate when the worktree serves the stock dev preview.

```sh
bash scripts/build-unraid.sh --version YYYY.MM.DD.NN --output /path/to/signed-output --signing-key /offline/release-private.pem
bash scripts/test-unraid-package.sh --trust-key /trusted/release-public.pem --scan-vulnerabilities /path/to/signed-output
```

In addition to the manifest, archive, and checksum, a signed build writes `impactguard.plg.sig` and the archive's `.sha256.sig` sidecar. The Ed25519 signatures cover the exact manifest bytes and the canonical checksum line containing the archive digest and filename. Keep the signing key offline and provision the public key through a channel independent of package hosting. CI uses temporary fixture keys and has no release key or publication authorization.

## Installation, update, and removal

In the stock WebGUI, open **Plugins → Install Plugin** and choose a channel.

- **Stable** is recommended for regular use and follows `main`. [Stable manifest](https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/main/impactguard.plg)
- **Dev** provides preview builds from `dev`. [Dev manifest](https://raw.githubusercontent.com/alexphillips-dev/ImpactGuard/dev/impactguard.plg)

**Plugins → Check for Updates** follows the installed manifest’s channel. To switch channels, install the target URL if its version is newer than the installed version. Stock Unraid rejects ordinary installs of the same or an older version. [Channel switching instructions](https://github.com/alexphillips-dev/ImpactGuard/wiki/Installation-and-Updates#switch-channels)

After installing ImpactGuard, open it from Unraid’s main navigation to run one read-only local capture. Use Refresh for another capture while the page is open. The earlier `/Settings/ImpactGuard` bookmark links to `/ImpactGuard`. Capture results and diagnostics stay under `/run/impactguard` until reboot.

### Signed install and update

For a signed release, verify the operator-supplied Ed25519 public key fingerprint through an independent channel before enrollment. Compute the local fingerprint using `openssl pkey -pubin -in release-public.pem -outform DER | sha256sum`. As root, place the approved public key at `/boot/config/plugins/impactguard/release-trust.pem` and protect the boot share from untrusted writers. For first installation or migration from a legacy preview, download `impactguard.plg` and `impactguard.plg.sig` to a private local directory, then run the following commands from that directory.

    openssl pkeyutl -verify -pubin -inkey /boot/config/plugins/impactguard/release-trust.pem \
      -rawin -sigfile impactguard.plg.sig -in impactguard.plg &&
      /usr/local/sbin/plugin install "$PWD/impactguard.plg"

On subsequent signed updates run `/usr/local/libexec/impactguard/install-verified <commit SHA>` from the Unraid terminal, using the SHA of the published signed build. The helper downloads the manifest and signature to a private directory, authenticates the manifest, then passes the verified local file to Unraid. A signed manifest omits `pluginURL` because the stock updater can execute a mutable manifest as root before a separate signature check. The installed local manifest participates in Unraid's normal boot installation. [Stock plugin install and update behavior](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix.plugin.manager/scripts/plugin)

Unraid validates the versioned archive's SHA-256 before activation. ImpactGuard stages a private copy, verifies its digest and signature, and gives that copy to Slackware's package tools. The installer retains the verified current archive for boot and one previous verified archive for rollback. A signed update with an older version or a missing, corrupted, or unauthenticated previous archive fails before stopping the installed watcher. The installer acquires the capture lock, stops the outgoing watcher, preserves the runtime snapshot, and requires an initial heartbeat from the new watcher before recording the verified checksum. If activation fails, the previous verified package and its watcher are restored.

For an in-place migration from a legacy preview, a maintainer must authenticate the existing package against a known release digest, sign its canonical archive checksum line, and provide the resulting `.txz.sha256.sig` for the corresponding cached archive. Generate the signed checksum from the original archive's directory with `sha256sum -- impactguard-<version>-x86_64-1.txz`. Compare its digest with the independently known official checksum before signing. The installer verifies that signature against the old cached archive and its existing digest-only cache record. If an authorized legacy signature is unavailable, remove the legacy plugin before installing the signed release. Removal clears boot-local history.

After that digest comparison, sign the legacy checksum offline and transfer only the signature into the server's plugin cache.

    archive=impactguard-YYYY.MM.DD.NN-x86_64-1.txz
    openssl pkeyutl -sign -inkey /offline/release-private.pem \
      -rawin -in "$archive.sha256" -out "$archive.sha256.sig"

For signing-key rotation, enroll the independently approved new key as `release-trust.pem` and retain the previous key as `release-rollback.pem` for the transition. The previous key only authorizes rollback of a cached package. If the signed upgrade fails, restore the old active key before reboot so the still-installed manifest can verify its package. Remove the rollback key once the previous retained package was signed by the new key. If a key is compromised, remove it from trust and migrate from a clean installation.

### Removal

Remove ImpactGuard through the Plugins page. Removal uses the exact installed Slackware package record and clears owned cache and runtime files. Operator-enrolled release keys, notification configuration, and unrelated files survive. If the package record conflicts with the registered manifest, restore the manifest for the installed version before retrying. Removal stops before cleanup if the record is missing while installed files or an active watcher remain, or if the watcher is still running and its shutdown script is unavailable. Reinstall the matching verified package and retry removal. A capture in progress may briefly delay removal.

When repairing the same version, use a separate verified copy of `impactguard.plg` in a private directory. From that directory run `plugin install "$PWD/impactguard.plg" forced`. The native plugin manager requires the separate path and the `forced` argument for this reinstall. Once the reinstall completes, retry removal from the Plugins page. [Unraid 7.4.1 reinstall handling](https://github.com/unraid/webgui/blob/7.4.1/emhttp/plugins/dynamix.plugin.manager/scripts/plugin#L692-L735)

## Runtime behavior

On every supported version, manual refresh runs in ImpactGuard and displays the capture outcome in the workspace. An open workspace can wake from a native Nchan hint and fetch updated status through the authenticated bridge. The Dashboard offers an ImpactGuard tile in its content manager that displays counts and collector coverage from the saved capture.

Native notifications are opt-in. Put a single line `enabled=yes` in `/boot/config/plugins/impactguard/notifications.cfg` to enable alerts for newly verified storage conditions. Unraid's notification settings control delivery. The plugin uses fixed alert categories and a link to the ImpactGuard page. Clearing the file disables these alerts. The configuration survives plugin removal.

## Source evidence and verification scope

The WebGUI registers `ImpactGuard.page` in `Tasks:85`, which places it after Apps when Apps is present and before Tools. The Plugins page uses `launch="ImpactGuard"` to open the same `/ImpactGuard` route. Unraid 7.2.9, 7.3.6, and 7.4.1 use the same task registration and basename routing. The native PHP dispatcher uses the local WebGUI session and native form CSRF behavior.

`ImpactGuardNavigation.page` uses Dynamix's global `Buttons` head integration to load versioned icon styles on each WebGUI page. The SVG mask targets the ImpactGuard navigation link and inherits its color. [Unraid 7.4.1 page asset loading](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/DefaultPageLayout.php#L150-L166)

The installed Plugins list reads the logo name from the manifest’s `icon` attribute and the description from the plugin’s packaged `README.md`. The shield PNG is installed under `/usr/local/emhttp/plugins/impactguard/images/`. [Unraid 7.4.1 Plugins list](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix.plugin.manager/include/ShowPlugins.php#L74-L100)

The workspace follows the `Theme--white`, `Theme--black`, `Theme--azure`, or `Theme--gray` class on the stock WebGUI document. The native page also passes through the layout's allowlisted `$theme` value. Standalone mode uses the browser's color preference. [Unraid 7.4.1 theme layout](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/DefaultPageLayout.php#L13-L17)

Diagram cards use the native Docker artwork caches by exact container name. The authenticated adapter reads bounded image files from the WebGUI cache first and the persistent Docker cache second. A generic card icon covers unavailable artwork. These presentation assets stay outside the inventory, history, and diagnostics. [Unraid 7.4.1 Docker icon cache](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix.docker.manager/include/DockerClient.php#L413-L435)

ImpactGuard publishes a fixed readiness hint through the native nginx Unix socket under its own Nchan channel and verifies the actual capture through its authenticated API. The native dashboard tile uses the documented custom tile registration seen in 7.2.9, 7.3.6, and 7.4.1. [7.4.1 native Nchan setup](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/etc/rc.d/rc.nginx) · [7.4.1 dashboard example](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/DashboardCustomTileExample.page-) · [7.4.1 notification helper](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/scripts/notify)

- [Unraid 7.4.1 page format and menu resolution](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/PageBuilder.php#L35-L81)
- [Unraid 7.4.1 main navigation renderer](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/DefaultPageLayout/Navigation/Main.php#L17-L27)
- [Unraid 7.3.6 main navigation renderer](https://github.com/unraid/webgui/blob/1926760cbfc7fceffa71c2407a56703acec36440/emhttp/plugins/dynamix/include/DefaultPageLayout/Navigation/Main.php#L17-L27)
- [Unraid 7.2.9 main navigation renderer](https://github.com/unraid/webgui/blob/5d7da3ddb3f084a1ae84e10672e10b28deea5c9c/emhttp/plugins/dynamix/include/DefaultPageLayout/Navigation/Main.php#L17-L27)
- [Unraid 7.4.1 WebGUI template routing](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/template.php#L65-L95)
- [Unraid 7.4.1 session authentication](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/auth-request.php#L1-L15)
- [Unraid 7.4.1 session and POST setup](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/local_prepend.php#L29-L58)
- [Unraid 7.3.6 session and POST setup](https://github.com/unraid/webgui/blob/1926760cbfc7fceffa71c2407a56703acec36440/emhttp/plugins/dynamix/include/local_prepend.php#L24-L50)
- [Unraid 7.2.9 session and form-only POST setup](https://github.com/unraid/webgui/blob/5d7da3ddb3f084a1ae84e10672e10b28deea5c9c/emhttp/plugins/dynamix/include/local_prepend.php#L24-L39)
- [Unraid 7.4.1 package validation and command order](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix.plugin.manager/scripts/plugin#L380-L527)
- [Unraid 7.4.1 plugin update and removal](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix.plugin.manager/scripts/plugin#L899-L977)
- [Unraid 7.2.9 plugin validation and execution](https://github.com/unraid/webgui/blob/5d7da3ddb3f084a1ae84e10672e10b28deea5c9c/emhttp/plugins/dynamix.plugin.manager/scripts/plugin#L374-L470)

The 7.4.1 package was used to inspect the shipped root filesystem. The bzroot and bzmodules members were checked against their published in-archive SHA-256 values cc678e9696ada4aa185db42c92f0fd3223f363a86228f6632b32a181e589d1d7 and 826dd6da9768772ddb9f7c4b6d26991ff13125bab7489d5a3ee6e80da3c3d20a. The images confirm /sbin/upgradepkg, /sbin/removepkg, /usr/bin/docker, /usr/bin/virsh, /usr/bin/setpriv, the native PHP-FPM socket and session parameters, and /usr/local/sbin/plugin. The actual boot script reinstalls the /boot/config/plugins/*.plg manifests and consumes previous download-only staged packages. [Official release catalog](https://docs.unraid.net/unraid-os/download_list/)

The package guard checks the manifest, curated notes, archive bytes and ownership, mode, exact file inventory, executable format, launch metadata, and inline script syntax. It compares the manifest with the rendered installer template and the executable with an independent local build from the current sources. For signed builds it also checks both detached signatures against a separately supplied key. After a signed publication, verify the exact downloaded bytes with `bash scripts/verify-dev-publication.sh <commit> --trust-key /trusted/release-public.pem`. On an authorized, running Unraid host, verify initial discovery coverage, unauthenticated WebGUI/API access rejection, behavior after reboot, upgrade through the applicable installer, and removal through the Plugins page. Use a sanitized screenshot and the exact Unraid and plugin versions in support reports.

The initial development package was exercised in a disposable Linux chroot using the vendor 7.4.1 plugin manager, Slackware package tools, and PHP CGI with the installed Unraid auto-prepend. The chroot used isolated network, mount, and process namespaces and a loopback-only package feed. It verified fresh installation, authenticated and unauthenticated requests, native CSRF rejection and acceptance, refresh with Docker and libvirt unavailable, snapshot preservation through upgrade, checksum rejection, rollback after a deliberate package activation failure, cached boot-style reinstallation, and removal that left unrelated files in place. The vendor binaries were exercised without a running Unraid kernel, WebGUI nginx instance, or live devices.
