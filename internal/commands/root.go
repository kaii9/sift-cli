package commands

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kaii9/sift-cli/internal/output"
)

// App encapsulates I/O streams and injectable dependencies for running CLI commands.
type App struct {
	Stdout    io.Writer
	Stderr    io.Writer
	LookupEnv func(string) (string, bool)
	Transport http.RoundTripper
	Now       func() time.Time
}

// NewApp creates a production App bound to os.Stdout / os.Stderr.
func NewApp() *App {
	return &App{
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
		LookupEnv: os.LookupEnv,
		Now:       time.Now,
	}
}

// Run dispatches raw CLI arguments (excluding argv[0]) and returns the process exit code.
func (a *App) Run(ctx context.Context, args []string) int {
	if a.Stdout == nil {
		a.Stdout = os.Stdout
	}
	if a.Stderr == nil {
		a.Stderr = os.Stderr
	}
	if a.LookupEnv == nil {
		a.LookupEnv = os.LookupEnv
	}

	if len(args) == 0 {
		_, _ = io.WriteString(a.Stdout, rootUsage)
		return output.ExitOK
	}

	// Reject --token even before subcommand dispatch.
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--token" || arg == "-token" || strings.HasPrefix(arg, "--token=") || strings.HasPrefix(arg, "-token=") {
			return a.fail(detectJSONIntent(args), output.NewError(
				"INVALID_ARGUMENT",
				"passing access tokens via command-line flags is disallowed for security; configure a chmod 600 config file or set SIFT_TOKEN",
				output.ExitInvalidArgs,
				false,
			))
		}
	}

	subcmd, rest, ok := extractSubcommand(args)
	if !ok {
		// Handle top-level --help / --version.
		for _, arg := range args {
			switch arg {
			case "-h", "--help":
				_, _ = io.WriteString(a.Stdout, rootUsage)
				return output.ExitOK
			case "-v", "--version":
				return a.runVersion(removeFlag(args, arg))
			}
		}
		return a.fail(detectJSONIntent(args), output.NewError(
			"INVALID_ARGUMENT",
			"missing subcommand; run `sift-cli --help` to see available commands",
			output.ExitInvalidArgs,
			false,
		))
	}

	switch subcmd {
	case "help":
		_, _ = io.WriteString(a.Stdout, rootUsage)
		return output.ExitOK
	case "version":
		return a.runVersion(rest)
	case "doctor":
		return a.runDoctor(ctx, rest)
	case "inspect":
		return a.runInspect(ctx, rest)
	case "download":
		return a.runDownload(ctx, rest)
	case "tasks":
		return a.runTasks(ctx, rest)
	case "search":
		return a.runSearch(ctx, rest)
	case "cloud":
		return a.runCloud(ctx, rest)
	default:
		return a.fail(detectJSONIntent(args), output.NewError(
			"INVALID_ARGUMENT",
			fmt.Sprintf("unknown command %q; run `sift-cli --help` for usage", subcmd),
			output.ExitInvalidArgs,
			false,
		))
	}
}

func (a *App) fail(asJSON bool, err *output.CLIError, secrets ...string) int {
	if asJSON {
		_ = output.WriteErrorJSON(a.Stdout, err, secrets...)
	} else {
		output.WriteErrorText(a.Stderr, err, secrets...)
	}
	return err.ExitCode
}

// extractSubcommand finds the first non-flag token (skipping global flag values like `--port 8787`)
// so both `sift-cli --json doctor` and `sift-cli doctor --json` work seamlessly.
func extractSubcommand(args []string) (string, []string, bool) {
	globalValFlags := map[string]bool{
		"--port": true, "-port": true,
		"--config": true, "-config": true,
		"--timeout": true, "-timeout": true,
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return "", nil, false
		}
		if globalValFlags[arg] {
			i++ // skip value
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		rest := make([]string, 0, len(args)-1)
		rest = append(rest, args[:i]...)
		rest = append(rest, args[i+1:]...)
		return arg, rest, true
	}
	return "", nil, false
}

func removeFlag(args []string, target string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if a != target {
			out = append(out, a)
		}
	}
	return out
}

const rootUsage = `sift-cli - Local CLI bridge for Sift (析流) Engine

Usage:
  sift-cli <command> [flags] [arguments]

Commands:
  doctor     Verify local Sift Engine connection, auth, and protocol version
  inspect    Classify a URL without fetching the webpage or queuing downloads
  download   Parse a single video webpage and submit a download task
  tasks      Query local media download queue or a specific task by ID
  search     Search local Sift library titles and indexed subtitle cues
  cloud      Inspect multi-target cloud sync status or upload a managed artifact
  version    Print client and protocol version

Global Flags:
  --json             Output a single structured JSON object on stdout
  --port <int>       Local loopback port (default: 8787, env: SIFT_PORT)
  --config <path>    Path to config JSON file (env: SIFT_CONFIG)
  --timeout <dur>    RPC timeout (default: 15s)
  -h, --help         Show help

Security:
  Always connects to 127.0.0.1 only with redirects disabled.
  Configure token in a 0600 config file or SIFT_TOKEN env var (never a CLI flag).
`
