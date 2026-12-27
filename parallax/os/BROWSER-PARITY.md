# Station browser roadmap

A builder should be able to open a project, sign in to a site, test a build, connect to another computer and resume work after a browser update, all in Station. Compare each step with stable Chrome and Edge on the same Windows machine.

## 1. Prove Remote desktop in a native tab

Shchytok builds Chromium’s `chrome` target for Linux and the Linux-hosted Ash development shell. In each build, choose **Remote desktop → Your computers** and **Remote desktop → One-time support**. Repeat with the launcher.

```sh
python3 parallax/tools/launch.py --configuration release --remote-desktop access
python3 parallax/tools/launch.py --configuration development --remote-desktop support
python3 parallax/tools/launch.py --configuration os-development --remote-desktop access
```

The native `AppMenuModelTest.RemoteDesktopTabs` browser test serves local responses at both destinations, checks the active profile and verifies tab reuse. Run it on a built checkout with `src/out/ParallaxStation/browser_tests --gtest_filter=AppMenuModelTest.RemoteDesktopTabs`.

Check both actions in each profile with the browser closed and running. Verify the [official Google destination](https://support.google.com/chrome/answer/1649523?hl=en), visible address, active profile and original tab. Record navigation, sign-in and connection as separate results. With a consenting tester and a spare host, verify keyboard focus, fullscreen, reconnect and Stop Sharing. Keep credentials, support codes and screen contents out of evidence.

## 2. Ship a native Windows build

Windows Station currently runs its React shell in WPF with WebView2. [Microsoft documents Google authentication restrictions in WebView2](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/browser-features#google-authentication).

Add Windows x64 development and release presets, a native launcher and Windows branding. As an interim integration, the Windows Station package can ship the complete Parallax browser under `Browser\chrome.exe` next to `Parallax.Station.exe`. Test that a launch from a workspace resolves to its own browser profile and that missing builds leave the choice of an external browser explicit. Build from a clean checkout using the [Chromium Windows toolchain](https://chromium.googlesource.com/chromium/src/+/main/docs/windows_build_instructions.md) for the pinned revision. Give Chromium ownership of the Station window and tabs. Move the workspace into a trusted browser surface. Keep terminal and credential operations behind narrowly scoped native calls. Verify ordinary pages cannot call them.

Require a signed installer on a clean Windows machine. Test launch, user-selected default browser registration, link opening, workspace isolation, crash recovery, upgrade and uninstall. Repeat the Remote desktop checks there.

## 3. Measure everyday use

| Journey | Check in Station, Chrome and Edge |
| --- | --- |
| Resume work | Pin, group, detach, close and restore tabs. Check bookmarks, history, private windows and separate profiles. |
| Build and debug | Open localhost, inspect requests in DevTools, test permissions and run a local extension through install, update and removal. |
| Use a web app | Test passkeys, uploads, downloads, PDF printing, camera, microphone, screen sharing and permission revocation. |
| Work across displays | Check keyboard-only navigation, screen reader labels, zoom, mixed DPI, sleep and wake. |

Run Chromium browser tests and relevant [web-platform tests](https://chromium.googlesource.com/chromium/src/+/main/docs/testing/web_platform_tests.md). Record browser versions, pass, fail or untested for each step, plus repeated startup time and memory use under the same workload. Track [Google profile sync](https://www.chromium.org/developers/how-tos/api-keys/), [Edge sign-in](https://learn.microsoft.com/en-us/deployedge/microsoft-edge-security-identity), extension stores and licensed media separately. Each needs its own support and distribution review.

## 4. Maintain every release

Monitor [stable versions](https://developer.chrome.com/docs/web-platform/versionhistory/guide) and [security fixes](https://chromereleases.googleblog.com/). Update `parallax/upstream.json`, import into a clean tree, reapply reviewed Station changes and rerun all gates. Keep sandboxing enabled. Stage signed automatic updates, reject tampered packages and rehearse interrupted updates and recovery with a compatible patched build. Block rollout on unresolved critical security, profile loss or isolation failures.
