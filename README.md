# Brokaver · بروکاور

این مخزن با Go 1.26 به‌صورت مستقل ساخته می‌شود. برای نصب گرافیکی، تنظیمات امنیتی و ارتقا [راهنمای بروکا](https://github.com/Broka-org/Broka/blob/main/docs/architecture.md) را بخوانید.

```sh
make check build
```

Run bin/broka-setup -root "$HOME/broka-data" -source https://github.com/Broka-org/Broka/releases/latest/download over an SSH tunnel to port 7139. Use the private setup token from the console. Use -run pages to serve mapped static sites on loopback. Keep the root and secrets private.

This component includes the shared packages it needs for a reproducible stand-alone build. The [release workspace](https://github.com/Broka-org/Broka) publishes the compatible distribution. Optional [plugins](https://github.com/Broka-org/Broka-Plugins) and [styles](https://github.com/Broka-org/Broka-Styles) have independent repositories.

## GitHub Releases

Start bin/broka-setup -root "$HOME/broka-data" without a source flag to use the signed GitHub channels. Open /releases on the local installer to browse programs, styles and extensions. The page checks official signatures on startup and every 30 minutes while running. Use the private setup token to change an installation. For disconnected installations supply an absolute release directory with -source. A local signing key must stay offline.
