# Brokaver · بروکاور

این مخزن با Go 1.26 به‌صورت مستقل ساخته می‌شود. برای نصب گرافیکی، تنظیمات امنیتی و ارتقا [راهنمای بروکا](https://github.com/Broka-org/Broka/blob/main/docs/architecture.md) را بخوانید.

```sh
make check build
```

Run `bin/broka-setup -root "$HOME/broka-data"` over an SSH tunnel to port 7139. Use the private setup token from the console. Use -run pages to serve mapped static sites on loopback. Keep the root and secrets private.

This component includes the shared packages it needs for a reproducible stand-alone build. The [release workspace](https://github.com/Broka-org/Broka) publishes the compatible distribution. Optional [plugins](https://github.com/Broka-org/Broka-Plugins) and [styles](https://github.com/Broka-org/Broka-Styles) have independent repositories.

## GitHub Releases

Start bin/broka-setup -root "$HOME/broka-data" without a source flag to use the signed GitHub channels. Open /releases on the local installer to browse programs, styles and extensions. The page checks official signatures on startup and every 30 minutes while running. Use the private setup token to change an installation. For disconnected installations supply an absolute release directory with -source. A local signing key must stay offline.

## Signed downloads

[Standalone Linux amd64 installer](https://raw.githubusercontent.com/Broka-org/Broka-Packages/signed/installer/brokaver-linux-amd64) · [Receipt and offline installation](https://github.com/Broka-org/Broka-Packages/tree/signed). SHA-256 for the standalone 18 build is `0b426f638944f34afbfd4d00ee6c4528e2c7e5dfcffe4197c6b81f71a568ed2f`.

Automatic selection compares GitHub Releases and the signed combined branch. It requires a complete trusted community release at version 17 or later. A custom source or key keeps its own trust boundary. The original v17 program catalog remains available unchanged.

[Broka AI setup](https://github.com/Broka-org/Broka/blob/main/docs/release-18.md) is optional. You can install AI tools with any theme and add a provider later. The wizard sends credentials to the bootstrap process only. It keeps the provider token out of the installer state file.
