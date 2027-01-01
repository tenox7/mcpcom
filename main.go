package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"runtime/debug"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const instructions = `mcpcom drives serial ports (RS-232, USB serial adapters) like minicom, picocom or screen.
- port-list shows the devices; port-open opens one. Every other tool takes port, its name; leave it out while one port is open.
- mcpcom reads all the time into a buffer, so nothing is lost while you think. Positions in it are cursors (byte counts). read returns what is new since the last read or expect and moves the cursor; cursor and last read older data again.
- Don't sleep: expect waits for a text (a prompt) or for quiet. Give the prompt alone, e.g. "$ ": old systems put CR, LF and NUL padding before it in odd orders. expect with send types a command and waits for its answer in one call; its patterns count after the echo of the command. write moves the read cursor to the end, so the next expect sees the answer, not an old prompt.
- In write, expect send and watch send a newline is the Enter key (CR unless port-open enter says otherwise). Escapes \r \n \t \e \xNN work; \x03 is Ctrl-C.
- read shows text with LF line ends and without terminal escape codes; format raw shows every byte, hex and base64 too.
- watch-add acts on its own, faster than you can: when a text comes or an input line changes it sends text, a break or sets DTR/RTS. E.g. stop autoboot, answer --More--. Hits show in read, expect, port-status and watch-list.
- A computer drives only DTR, RTS and break. CTS, DSR, DCD and RI come from the other end: signals reads them and waits for a change.
- send-file and receive-file move files with XMODEM or YMODEM (rx, sx, rb, sb, U-Boot loadx and loady). send-file raw text types a text file, each line end as Enter.
- A device that goes away (USB unplugged, board reset) is opened again when it comes back; the buffer stays. A pseudo terminal (/dev/ttys012, /dev/pts/3, e.g. of an emulator) is not, its name goes to other programs: port-close it, then port-open the new one.`

var bufferKB = flag.Int("buffer", 1024, "receive buffer of each port, in KiB")

// defaults come from flags, else from the environment: sudo drops the
// environment, flags pass through it.
var defaults struct {
	device, baud, frame, flow, enter string
}

func init() {
	flag.StringVar(&defaults.device, "device", os.Getenv("MCPCOM_DEVICE"), "device to open at start, and default of port-open (or MCPCOM_DEVICE)")
	flag.StringVar(&defaults.baud, "baud", os.Getenv("MCPCOM_BAUD"), "default baud, else 9600 (or MCPCOM_BAUD)")
	flag.StringVar(&defaults.frame, "frame", os.Getenv("MCPCOM_FRAME"), "default frame, e.g. 8N1 or 7E1 (or MCPCOM_FRAME)")
	flag.StringVar(&defaults.flow, "flow", os.Getenv("MCPCOM_FLOW"), "default flow control: none, rtscts or xonxoff (or MCPCOM_FLOW)")
	flag.StringVar(&defaults.enter, "enter", os.Getenv("MCPCOM_ENTER"), "what a newline sends: cr, lf or crlf (or MCPCOM_ENTER)")
}

func serverVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" {
		return "unknown"
	}
	return info.Main.Version
}

func newServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "mcpcom", Version: serverVersion()}, &mcp.ServerOptions{Instructions: instructions})
	addTools(s)
	return s
}

// openAtStart opens the default device before the first call, so the
// buffer holds everything from the start.
func openAtStart() {
	if defaults.device == "" {
		return
	}
	res, _, _ := openTool(context.Background(), nil, OpenArgs{})
	if res.IsError {
		log.Printf("open %s: %s", defaults.device, res.Content[0].(*mcp.TextContent).Text)
	}
}

func main() {
	version := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *version {
		fmt.Println("mcpcom", serverVersion())
		return
	}
	openAtStart()
	err := newServer().Run(context.Background(), &mcp.StdioTransport{})
	closeAll()
	if err != nil && !errors.Is(err, io.EOF) {
		log.Fatalf("server: %v", err)
	}
}
