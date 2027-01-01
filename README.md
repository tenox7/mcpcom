# mcpcom

Serial port MCP server, like minicom, picocom or screen, for an AI agent. For macOS and Linux.

mcpcom reads the port all the time into a buffer. Nothing is lost while the agent thinks.

## Quick start

```bash
claude mcp add -s user mcpcom -- go run github.com/tenox7/mcpcom@latest
```

To open a port at start and keep everything from the first byte, set the device:

```bash
claude mcp add -s user -e MCPCOM_DEVICE=/dev/ttyUSB0 -e MCPCOM_BAUD=115200 mcpcom -- go run github.com/tenox7/mcpcom@latest
```

## Tools

| Tool | What it does |
|---|---|
| `port-list` | List the serial devices, and the ports open in mcpcom |
| `port-open` | Open a port: baud, frame (`8N1`, `7E1`), flow (`none`, `rtscts`, `xonxoff`), DTR, RTS, log file |
| `port-close` | Close a port |
| `port-status` | Settings, lines, byte counts, buffer, cursor, events |
| `port-config` | Change baud, frame, flow, enter, delays of an open port |
| `read` | Return what is new in the buffer. Also older data, by cursor or last bytes. Format text, raw, hex, base64 |
| `write` | Send text with escapes (`\r` `\n` `\e` `\x03`) or hex |
| `expect` | Wait for text or for quiet. With `send`, type a command and wait for its answer |
| `break` | Send a break |
| `signals` | Set or pulse DTR and RTS. Read and wait for CTS, DSR, DCD, RI |
| `flush` | Drop the system's input and output queues |
| `watch-add` | On a text or a line change, at once: send text, send a break, set DTR or RTS |
| `watch-list` | List the watches and their hits |
| `watch-del` | Remove a watch |
| `send-file` | Send a file with XMODEM, XMODEM-1K, YMODEM, or as it is |
| `receive-file` | Receive a file with XMODEM or YMODEM |

A computer drives only DTR, RTS and break. CTS, DSR, DCD and RI come from the other end.

A device that goes away, such as an unplugged USB adapter, opens again when it comes back.
A pseudo terminal (`/dev/ttys012`, `/dev/pts/3`) does not: its name goes to other programs.

## Settings

| Flag | Environment | Default for |
|---|---|---|
| `-device` | `MCPCOM_DEVICE` | `device` of `port-open`; mcpcom opens it at start |
| `-baud` | `MCPCOM_BAUD` | `baud`, else 9600 |
| `-frame` | `MCPCOM_FRAME` | `frame`, else `8N1` |
| `-flow` | `MCPCOM_FLOW` | `flow`, else `none` |
| `-enter` | `MCPCOM_ENTER` | what a newline sends: `cr` (default), `lf`, `crlf` |
| `-buffer` | | buffer of each port in KiB, else 1024 |

## Permissions

- macOS: `/dev/cu.*` needs no root.
- Linux: add the user to the group of the device, usually `dialout`, then log in again: `sudo usermod -aG dialout $USER`.
- Linux, without a change to the user: give only the binary that group: `sudo chgrp dialout /usr/local/bin/mcpcom && sudo chmod g+s /usr/local/bin/mcpcom`.

Use root only when nothing else works. As root, the agent can read and write any file through mcpcom.

1. Put the binary where only root can write: `sudo cp mcpcom /usr/local/bin/`.
2. Let it run without a password: `sudo visudo -f /etc/sudoers.d/mcpcom`, add `USER ALL=(root) NOPASSWD: /usr/local/bin/mcpcom`.
3. Add it: `claude mcp add mcpcom -- sudo -n /usr/local/bin/mcpcom -device /dev/ttyUSB0`. sudo drops the environment: use flags.

Files that mcpcom makes under sudo belong to the sudo user.

## Build

```bash
make
make test
```

## License

MIT, see [LICENSE](LICENSE).
