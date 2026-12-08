# Build and verify the Unraid 7 development package

ImpactGuard ships an amd64 Linux Go binary plus a native WebGUI adapter. The dev branch package targets Unraid 7.2.9 and later stable releases in the 7.2, 7.3, and 7.4 series. Source review and disposable package tests establish the recorded compatibility evidence. Installation and browser behavior on a running Unraid system require an authorized tester.

## Build

Run from a GNU/Linux checkout or a Linux shell in WSL with Go, GNU tar, xz, Python 3.11 or later, and coreutils. Choose a new monotonically increasing date-based dev version for each changed shipped payload. The first part is the calendar date and the last two digits are the build number.

    bash scripts/build-unraid.sh --version YYYY.MM.DD.NN --dry-run
    bash scripts/check.sh
    bash scripts/smoke.sh
    bash scripts/build-unraid.sh --version YYYY.MM.DD.NN
    bash scripts/test-unraid-package.sh --scan-vulnerabilities

The build writes `impactguard.plg` and `archive/impactguard-<version>-x86_64-1.txz` with a same-name `.sha256` sidecar. Use `--output` for a disposable verification directory. The builder and verifier use pinned Go 1.26.12. The vulnerability flag scans the command's source and the exact extracted executable after byte verification. If a version already has different bytes, choose a new version.

The package publishes the native pages and PHP bridge to /usr/local/emhttp/plugins/impactguard/ and the browser CSS, JavaScript, and navigation SVG to the package-version directory under assets/. The Go executable, browser document, version marker, and license are installed under /usr/local/libexec/impactguard/. Graph snapshots remain outside the WebGUI document root. The package starts a local inventory watcher with no listening socket.

## Installation, update, and removal

Install the verified dev manifest from Plugins → Install Plugin. After installation, open ImpactGuard from Unraid’s main navigation to run one read-only local capture. Use Refresh for another capture while the page is open. The earlier `/Settings/ImpactGuard` bookmark links to `/ImpactGuard`. Capture results and diagnostics stay under `/run/impactguard` until reboot.

Unraid validates the versioned archive's SHA-256 before activation, and ImpactGuard repeats that check. The installer retains the verified current archive for boot and one previous verified archive for rollback. An upgrade with a missing or corrupted previous cache fails before modifying installed files. The installer acquires the capture lock, stops the outgoing watcher, preserves the runtime snapshot, and requires an initial heartbeat from the new watcher before committing the checksum. Failure triggers cleanup of the candidate and, on upgrade, restoration of the verified previous archive and its watcher when present.

Remove ImpactGuard through the Plugins page. Its removal script uses the exact installed Slackware package record, deletes owned cache and runtime files, and leaves unrelated files and directories alone. If the live package record conflicts with the registered manifest, removal stops before cleanup. Restore the manifest for the installed version before retrying. A capture in progress may briefly delay removal. To return to an earlier dev build, remove the current build through Plugins and install the manifest at the earlier published Git commit. For ordinary dev updates, use Unraid's check for updates from the Plugins page.

On Unraid 7.4, manual refresh can run in the native task tray. The capture appears as **Refresh ImpactGuard inventory**. Versions 7.2 and 7.3 use the direct refresh request. An open workspace can wake from a native Nchan hint and fetch updated status through the authenticated bridge. The Dashboard offers an ImpactGuard tile in its content manager that displays counts and collector coverage from the saved capture.

Native notifications are opt-in. Put a single line `enabled=yes` in `/boot/config/plugins/impactguard/notifications.cfg` to enable alerts for newly verified storage conditions. Unraid's notification settings control delivery. The plugin uses fixed alert categories and a link to the ImpactGuard page. Clearing the file disables these alerts. The configuration survives plugin removal.

## Source evidence and verification scope

The WebGUI registers `ImpactGuard.page` in `Tasks:85`, which places it after Apps when Apps is present and before Tools. The Plugins page uses `launch="ImpactGuard"` to open the same `/ImpactGuard` route. Unraid 7.2.9, 7.3.6, and 7.4.1 use the same task registration and basename routing. The native PHP dispatcher uses the local WebGUI session and native form CSRF behavior.

`ImpactGuardNavigation.page` uses Dynamix's global `Buttons` head integration to load versioned icon styles on each WebGUI page. The SVG mask targets the ImpactGuard navigation link and inherits its color. [Unraid 7.4.1 page asset loading](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/DefaultPageLayout.php#L150-L166)

The installed Plugins list reads the logo name from the manifest’s `icon` attribute and the description from the plugin’s packaged `README.md`. The shield PNG is installed under `/usr/local/emhttp/plugins/impactguard/images/`. [Unraid 7.4.1 Plugins list](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix.plugin.manager/include/ShowPlugins.php#L74-L100)

The workspace follows the `Theme--white`, `Theme--black`, `Theme--azure`, or `Theme--gray` class on the stock WebGUI document. The native page also passes through the layout's allowlisted `$theme` value. Standalone mode uses the browser's color preference. [Unraid 7.4.1 theme layout](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/DefaultPageLayout.php#L13-L17)

Diagram cards use the native Docker artwork caches by exact container name. The authenticated adapter reads bounded image files from the WebGUI cache first and the persistent Docker cache second. A generic card icon covers unavailable artwork. These presentation assets stay outside the inventory, history, and diagnostics. [Unraid 7.4.1 Docker icon cache](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix.docker.manager/include/DockerClient.php#L413-L435)

The Unraid 7.4.1 task resolver starts fixed executable names under installed plugin script directories and adds a literal `nchan` argument. Its publisher hook mirrors bounded plugin progress into the shared task tray. ImpactGuard publishes a fixed readiness hint through the native nginx Unix socket and verifies the actual capture through its authenticated API. The native dashboard tile uses the documented custom tile registration seen in 7.2.9, 7.3.6, and 7.4.1. [7.4.1 task queue](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/include/TaskQueue.php) · [7.4.1 native Nchan setup](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/etc/rc.d/rc.nginx) · [7.4.1 dashboard example](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/DashboardCustomTileExample.page-) · [7.4.1 notification helper](https://github.com/unraid/webgui/blob/6ed056248a1ffa5d99f1bf4339aab43d50bddd68/emhttp/plugins/dynamix/scripts/notify)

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

The package guard checks manifest order, archive bytes and ownership, mode, exact file inventory, executable format, launch metadata, and inline script syntax. It compares the manifest with the rendered installer template and the executable with an independent local build from the current sources. On an authorized, running Unraid host verify initial discovery coverage, unauthenticated WebGUI/API access rejection, behavior after reboot, and upgrade and removal through the Plugins page. Use a sanitized screenshot and the exact Unraid and plugin versions in support reports.

The initial development package was exercised in a disposable Linux chroot using the vendor 7.4.1 plugin manager, Slackware package tools, and PHP CGI with the installed Unraid auto-prepend. The chroot used isolated network, mount, and process namespaces and a loopback-only package feed. It verified fresh installation, authenticated and unauthenticated requests, native CSRF rejection and acceptance, refresh with Docker and libvirt unavailable, snapshot preservation through upgrade, checksum rejection, rollback after a deliberate package activation failure, cached boot-style reinstallation, and removal that left unrelated files in place. The vendor binaries were exercised without a running Unraid kernel, WebGUI nginx instance, or live devices.
