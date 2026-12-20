package app

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

// CLIOptions holds the flags accepted by the desktop entry point.
type CLIOptions struct {
	Port    string
	Baud    int
	Config  string
	Connect bool
}

// ParseCLI parses command-line arguments into CLIOptions. Usage text is
// written to out (stderr in main); nil discards it.
func ParseCLI(args []string, out io.Writer) (CLIOptions, error) {
	if out == nil {
		out = io.Discard
	}
	var opts CLIOptions
	fs := flag.NewFlagSet("serialassistant", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&opts.Port, "port", "", "serial port to select (e.g. /dev/ttyUSB0 or VIRTUAL_IOT)")
	fs.IntVar(&opts.Baud, "baud", 0, "baud rate in 50..12000000; 0 keeps the default")
	fs.StringVar(&opts.Config, "config", "", "JSON configuration profile to import")
	fs.BoolVar(&opts.Connect, "connect", false, "open the selected port after the window starts")
	if err := fs.Parse(args); err != nil {
		return CLIOptions{}, err
	}
	if fs.NArg() > 0 {
		return CLIOptions{}, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	if opts.Baud < 0 {
		return CLIOptions{}, fmt.Errorf("invalid baud rate %d", opts.Baud)
	}
	if opts.Baud > 0 {
		if err := (serial.Settings{
			Port: "cli", BaudRate: opts.Baud, DataBits: 8, StopBits: 1,
		}).Validate(); err != nil {
			return CLIOptions{}, err
		}
	}
	return opts, nil
}

// ApplyCLI applies parsed flags to the model before the window is created.
// Config is imported first, so explicit --port/--baud flags override it.
func (m *Model) ApplyCLI(opts CLIOptions) error {
	if opts.Config != "" {
		data, err := os.ReadFile(opts.Config)
		if err != nil {
			return fmt.Errorf("读取配置失败: %w", err)
		}
		if err := m.ImportConfig(data); err != nil {
			return fmt.Errorf("导入配置失败: %w", err)
		}
	}
	if opts.Port != "" {
		m.SelectedPort = opts.Port
		found := false
		for _, name := range m.PortNames {
			if name == opts.Port {
				found = true
				break
			}
		}
		if !found {
			m.PortNames = append(m.PortNames, opts.Port)
		}
	}
	if opts.Baud > 0 {
		baud := strconv.Itoa(opts.Baud)
		known := false
		for _, option := range BaudRateOptions {
			if option == baud {
				known = true
				break
			}
		}
		if known {
			m.SelectedBaud = baud
		} else {
			m.SelectedBaud = "自定义"
			m.CustomBaud = baud
		}
	}
	return nil
}
