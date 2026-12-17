# be5000-downgrade

[한국어](README.md) · English

A Go CLI tool for macOS that downgrades the Xiaomi BE5000 (RD18) stock firmware from 1.0.91 to 1.0.53. It can optionally integrate [xmir-patcher](https://github.com/openwrt-xiaomi/xmir-patcher) to gain root and install permanent SSH right after the downgrade.

The full sequence from downgrade to xmir-patcher and OpenWrt installation is in [docs/GUIDE.md](docs/GUIDE.md) (Korean).

> [!CAUTION]
> **Wrong power-cut timing can brick the router. Use it only on a BE5000 you own.**
>
> - To bypass the stock bootloader's downgrade refusal, this tool deliberately asks you to cut power while firmware is being written.
> - Unbricking may require UART recovery: [xiaomi-be5000-openwrt UART recovery guide](https://github.com/pabragin/xiaomi-be5000-openwrt)
> - Settings/data may be erased.
> - The only validated combination is BE5000 stock 1.0.91 → 1.0.53. Other versions/models are not guaranteed.
> - This repository does not contain Xiaomi firmware binaries. Firmware is downloaded from Xiaomi's official servers.

## How it works

The BE5000 uses A/B partitions (`rootfs` / `rootfs_slave`), and the stock bootloader refuses to install a lower firmware version. This tool defeats the version check as follows:

1. Stage 1: Stream 1.0.91 over TFTP and ask you to cut power 12 seconds after the transfer completes, interrupting the write to the inactive rootfs → its version metadata is damaged.
2. Stage 2: Do the same with 1.0.91 and cut power 5 seconds after transfer → the other rootfs version metadata is damaged as well.
3. Stage 3: 1.0.53 is now accepted. After sending 1.0.53, do not unplug power yet. When flashing finishes and the router is waiting to reboot, the blue LED blinks (usually about 2 minutes).
4. When the blue LED blinks, unplug the power, plug it back in to reboot, then press Enter. The downgrade is complete once the router responds at `192.168.31.1`.

Stock bootloader TFTP recovery details:

- The Mac is configured as `192.168.31.100/24`, running DHCP (fixed `192.168.31.2`, bootfile `C0A81F02.img`, TFTP server `192.168.31.100`) and a TFTP server.
- Unplug the router, hold Reset while powering it on, and release Reset when the LED blinks orange to enter recovery mode.
- The bootloader requests files named like `C0A81F01`–`C0A81F05`; the server ignores the requested name and serves the firmware for the current stage.

### Stage summary

| Stage | Firmware sent | After transfer |
|---|---|---|
| 1 | 1.0.91 | 12s countdown → unplug power now → Enter to start stage 2 |
| 2 | 1.0.91 | 5s countdown → unplug power now → Enter to start stage 3 |
| 3 | 1.0.53 | Do NOT unplug yet. Wait for blue blinking (flashing done, waiting to reboot, ~2 min) → unplug and replug power → press Enter → wait for `192.168.31.1` to respond |
| 4 (optional) | – | Enter to start stage 4 (chance to finish web setup) → xmir-patcher `connect.py` → `install_ssh.py` → verify SSH |

## Requirements

- macOS (Apple Silicon / Intel)
- USB Ethernet adapter or built-in Ethernet, connected to a router LAN port
- Release binary, or Go 1.27+ when building from source
- `brew install dnsmasq` only when using `--dhcp dnsmasq`
- Python 3.8+ and a clone of [xmir-patcher](https://github.com/openwrt-xiaomi/xmir-patcher) only when using `--with-xmir` / `--stage xmir`

## Install and build

```sh
# Build from source
git clone https://github.com/jeonjw85/be5000-downgrade && cd be5000-downgrade
make build            # bin/be5000-downgrade
make test             # unit tests
make vet              # go vet
```

Alternatively use `go install github.com/jeonjw85/be5000-downgrade/cmd/be5000-downgrade@latest`, or the `be5000-downgrade-darwin-arm64` / `be5000-downgrade-darwin-amd64` release binaries.

## Usage

```sh
# 1. Environment check (no network changes, no flashing)
sudo ./bin/be5000-downgrade doctor

# 2. Default 3-stage downgrade (built-in DHCP)
sudo ./bin/be5000-downgrade

# Same verified combination as the original scripts (dnsmasq)
sudo ./bin/be5000-downgrade --dhcp dnsmasq

# Run xmir-patcher automatically after stage 3
sudo ./bin/be5000-downgrade --with-xmir --xmir-dir ../xmir-patcher

# Run only the xmir integration when already on 1.0.53
sudo ./bin/be5000-downgrade --stage xmir --xmir-dir ../xmir-patcher
```

The tool:
1. Checks root/macOS/firmware (downloads and verifies SHA-256), then auto-detects the network interface and macOS service name.
2. Sets the Mac to `192.168.31.100/24`, starts the DHCP/TFTP servers, and warns if another interface (e.g. Wi-Fi) has a `192.168.31.x` address.
3. Shows recovery-mode instructions for each stage, transfer progress, and the power-cut countdown. Every stage transition is gated by Enter. After stages 1 and 2, press Enter while the power is still unplugged; the next stage then prints the Reset+power recovery instructions (1→2, 2→3). After stage 3 blue LED, replug power then press Enter; stage 4 waits for Enter before starting xmir.
4. On Ctrl+C or error, stops DHCP/TFTP and restores the original network configuration. If automatic restore fails, it prints the manual commands.

### Flags

| Flag | Default | Description |
|---|---|---|
| `--stage all\|1\|2\|3\|xmir` | `all` | Stage to run. `all` runs stages 1–3 (plus 4 with `--with-xmir`) |
| `--with-xmir` | `false` | Run xmir-patcher after stage 3 in `all` mode |
| `--xmir-dir PATH` | auto-detect | xmir-patcher directory (`--xmir-dir` → `./xmir-patcher` → `../xmir-patcher`) |
| `--break-fw PATH` | auto-download | Local 1.0.91 firmware file (must match the known SHA-256) |
| `--target-fw PATH` | auto-download | Local 1.0.53 firmware file (must match the known SHA-256) |
| `--iface NAME` | auto-detect | Network interface (e.g. `en5`) |
| `--service NAME` | auto-detect | macOS network service name (e.g. `AX88179B`, `USB 10/100/1000 LAN`) |
| `--dhcp builtin\|dnsmasq` | `builtin` | DHCP backend. `builtin` is built into the Go binary; `dnsmasq` requires `brew install dnsmasq` |
| `--lang auto\|ko\|en` | `auto` | Output language. `auto` follows the system locale |
| `--cut1 DURATION` | `12s` | Power-cut alert time after stage 1 transfer |
| `--cut2 DURATION` | `5s` | Power-cut alert time after stage 2 transfer |
| `--ready-timeout DURATION` | `8m` | Stage 3 wait limit for `192.168.31.1` (warns and keeps polling after it) |
| `--version` | | Print version |
| `--help` | | Show help |

### Single-stage runs

```sh
sudo ./bin/be5000-downgrade --stage 1   # send 1.0.91 → 12s alert → Enter to exit
sudo ./bin/be5000-downgrade --stage 2   # send 1.0.91 → 5s alert → Enter to exit
sudo ./bin/be5000-downgrade --stage 3   # send 1.0.53 → wait for blue LED, power-cycle & Enter → wait for response → restore network
```

In single-stage 1/2 runs, after the power-cut alert the tool prints "After unplugging the power, press Enter to restore the network and exit." Single-stage 3 waits for you to power-cycle the router after the blue LED blinks and press Enter, then waits for `192.168.31.1` to respond; there is no early exit before that.

## xmir-patcher integration

- xmir-patcher source is not bundled. Clone it beforehand:
  ```sh
  git clone https://github.com/openwrt-xiaomi/xmir-patcher
  ```
- With `--with-xmir` (or `--stage xmir`):
  1. Finds the xmir-patcher directory and checks for `connect.py`, `install_ssh.py`, and `requirements.txt`. If missing, prints the clone command and stops.
  2. If `venv/bin/python` is missing, prepares it with `python3 -m venv venv` and `pip install -r requirements.txt`.
  3. Runs `connect.py`. You must enter the stock router web admin password in the terminal. If first-boot setup is needed, complete it at `http://192.168.31.1` first.
  4. On success, runs `install_ssh.py` and verifies the SSH banner at `192.168.31.1:22`.
- If the xmir step fails, the downgrade (stages 1–3) has already succeeded. The tool reports this and restores the network.
- Settings applied by xmir-patcher (including the root password) follow upstream behavior. Change the password after installation for security.

## Firmware sources and verification

Firmware is downloaded automatically from Xiaomi's official servers and cached in `~/Library/Caches/be5000-downgrade` (or under the `SUDO_USER` home when run with `sudo`).

| Version | Filename | Size | SHA-256 | Official download |
|---|---|---|---|---|
| 1.0.91 | `miwifi_rd18_firmware_05f43_1.0.91.bin` | 30,152,712 | `27968aaa3efa56e7a90a6ef7da7a51f392f612d49b1948d5de20a9304f3e417b` | [bigota](https://bigota.miwifi.com/xiaoqiang/rom/rd18/miwifi_rd18_firmware_05f43_1.0.91.bin) · [cdn](https://cdn.cnbj1.fds.api.mi-img.com/xiaoqiang/rom/rd18/miwifi_rd18_firmware_05f43_1.0.91.bin) |
| 1.0.53 | `miwifi_rd18_firmware_6c571_1.0.53.bin` | 31,069,192 | `cdc567abd5b9d4ff10adb02ee9592575640e5607135a4588f05e7bdc2cab17d0` | [bigota](https://bigota.miwifi.com/xiaoqiang/rom/rd18/miwifi_rd18_firmware_6c571_1.0.53.bin) · [cdn](https://cdn.cnbj1.fds.api.mi-img.com/xiaoqiang/rom/rd18/miwifi_rd18_firmware_6c571_1.0.53.bin) |

If downloads are blocked, download manually from the links above and pass them with `--break-fw` / `--target-fw`. Local files must also match the SHA-256 values above.

## Troubleshooting

- Interface detection fails / multiple candidates: specify them explicitly, e.g. `--iface en5 --service "USB 10/100/1000 LAN"`. Use `networksetup -listallhardwareports` to list names.
- Wi-Fi conflict warning: if Wi-Fi (`en0`) has a `192.168.31.x` address, turn it off or change its address.
- UDP 67/69 in use: find the process with `sudo lsof -nP -iUDP:67 -iUDP:69` and stop it.
- No response after stage 3: right after the transfer, do not unplug power; wait until the blue LED blinks (~2 min). When it blinks, unplug the power, plug it back in, and press Enter. The router is not reachable at `192.168.31.1` before that, so the tool starts polling only after Enter. It keeps polling even after printing a timeout warning. Only Ctrl+C stops it.
- Network restore failed: run the printed `networksetup -setdhcp <service>` or `networksetup -setmanual <service> <IP> <mask> <router>` commands manually.
- xmir failure: the downgrade already succeeded. Check `python3 --version`, the xmir-patcher directory, and web setup/password, then rerun with `--stage xmir`.
- Looks bricked: the power-cut timing may have been off. Follow the UART recovery guide ([pabragin/xiaomi-be5000-openwrt](https://github.com/pabragin/xiaomi-be5000-openwrt)).

## Hardware verification status

This Go implementation has not yet been verified end-to-end on real hardware. Only unit tests (`go test ./...`) pass so far.

- [ ] Full stages 1–3 on a stock 1.0.91 BE5000 with `--dhcp dnsmasq`, confirming 1.0.53 after reboot (equivalent to the flow verified with the original scripts)
- [ ] Full stages 1–3 with `--dhcp builtin` (needs hardware verification)
- [ ] `--with-xmir`: `connect.py` → `install_ssh.py` complete and SSH reachable
- [ ] Single `--stage` runs and `doctor`
- [ ] Network restore after Ctrl+C

Until verified, prefer `--dhcp dnsmasq`, which mirrors the original `run-tftp.sh` + `dnsmasq` combination.

## Credits and license

- [pabragin/xiaomi-be5000-openwrt](https://github.com/pabragin/xiaomi-be5000-openwrt): BE5000 OpenWrt install/recovery docs and background on returning to stock
- [openwrt-xiaomi/xmir-patcher](https://github.com/openwrt-xiaomi/xmir-patcher): xmir-patcher (optional integration target)
- Firmware and trademarks belong to Xiaomi. This repository is not affiliated with Xiaomi.

Code and documentation in this repository are licensed under the [MIT License](LICENSE).
