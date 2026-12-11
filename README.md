# mcpcom

Serial port MCP server, like picocom or screen, for an AI agent. For macOS and Linux.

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

## Settings

| Environment | Default for |
|---|---|
| `MCPCOM_DEVICE` | `device` of `port-open`; mcpcom opens it at start |
| `MCPCOM_BAUD` | `baud`, else 9600 |
| `MCPCOM_FRAME` | `frame`, else `8N1` |
| `MCPCOM_FLOW` | `flow`, else `none` |
| `MCPCOM_ENTER` | what a newline sends: `cr` (default), `lf`, `crlf` |

Flag `-buffer KiB` sets the buffer of each port (default 1024).

## Permissions

- Linux: add the user to the group of the device, usually `dialout`: `sudo usermod -aG dialout $USER`.
- macOS: `/dev/cu.*` usually needs no root.
- Else run mcpcom with sudo: `claude mcp add mcpcom -- sudo -n /path/to/mcpcom`. Files it makes then belong to the sudo user.

## Build

```bash
make
make test
```

## License

MIT, see [LICENSE](LICENSE).
