# DarkSpin

## Welcome to the [darkspin.net](https://darkspin.net) project!

### Latest stable releases

- [windows amd64](https://github.com/darkspinnet/darkspin/releases/latest/download/darkspinner-windows-amd64.zip)
- [linux amd64](https://github.com/darkspinnet/darkspin/releases/latest/download/darkspinner-linux-amd64.zip)
- [darwin arm64](https://github.com/darkspinnet/darkspin/releases/latest/download/darkspinner-darwin-arm64.zip) for newer Macs
- [linux arm64](https://github.com/darkspinnet/darkspin/releases/latest/download/darkspinner-linux-arm64.zip) for crazy folks running it
- [darwin amd64](https://github.com/darkspinnet/darkspin/releases/latest/download/darkspinner-darwin-amd64.zip) for older Macs
- [windows win32](https://github.com/darkspinnet/darkspin/releases/latest/download/darkspinner-windows-win32.zip) for older Windows

On Windows, open the ZIP, double-click the program inside, and follow its setup steps.
On other platforms, extract DarkSpinner and place it in the root of your game installation.

See [INSTALL.md](INSTALL.md) for detailed installation and development instructions.

Every successful release from `main` updates the downloads above. Windows launchers on both previous channels automatically move to the same update feed.

Download Darkrun for [Windows amd64](https://github.com/darkspinnet/darkspin/releases/latest/download/darkrun-windows-amd64.zip) or [Linux amd64](https://github.com/darkspinnet/darkspin/releases/latest/download/darkrun-linux-amd64.zip).

### Host a headless server with Docker Compose

Follow the [Compose server setup guide](deployment/README.md) to download the setup ZIP, configure login and gameplay, and mount your required build-103 game installation for automatic content preparation. `darkrun bootstrap` supervises the server and manages scheduled binary updates with matching database backups and startup rollback. No repository clone or local build is required.

[Download the Compose setup ZIP](https://github.com/darkspinnet/darkspin/releases/latest/download/darkrun-compose.zip).
