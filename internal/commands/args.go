package commands

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kaii9/sift-cli/internal/output"
)

// GlobalFlags are common flags accepted before or after the subcommand and positional args.
type GlobalFlags struct {
	JSON       bool
	Port       int
	PortSet    bool
	ConfigPath string
	Timeout    time.Duration
	Help       bool
}

// flagSpec describes a command-specific flag.
type flagSpec struct {
	Name      string
	Alias     string
	TakesVal  bool
	Forbidden string // non-empty if the flag is explicitly disallowed (e.g., --token)
}

// parsedArgs holds separated global flags, command flags, and positional arguments.
type parsedArgs struct {
	Global     GlobalFlags
	Values     map[string]string
	Bools      map[string]bool
	SetFlags   map[string]bool
	Positional []string
}

func parseCommandArgs(rawArgs []string, specs []flagSpec) (*parsedArgs, *output.CLIError) {
	byName := map[string]flagSpec{
		"json":    {Name: "json", TakesVal: false},
		"port":    {Name: "port", TakesVal: true},
		"config":  {Name: "config", TakesVal: true},
		"timeout": {Name: "timeout", TakesVal: true},
		"help":    {Name: "help", Alias: "h", TakesVal: false},
		"h":       {Name: "help", Alias: "h", TakesVal: false},
		"token": {
			Name:      "token",
			TakesVal:  true,
			Forbidden: "passing access tokens via command-line flags is disallowed for security; configure a chmod 600 config file or set SIFT_TOKEN",
		},
	}
	for _, s := range specs {
		byName[s.Name] = s
		if s.Alias != "" {
			byName[s.Alias] = s
		}
	}

	res := &parsedArgs{
		Values:   map[string]string{},
		Bools:    map[string]bool{},
		SetFlags: map[string]bool{},
	}

	endOfFlags := false
	for i := 0; i < len(rawArgs); i++ {
		arg := rawArgs[i]
		if endOfFlags {
			res.Positional = append(res.Positional, arg)
			continue
		}
		if arg == "--" {
			endOfFlags = true
			continue
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			res.Positional = append(res.Positional, arg)
			continue
		}

		// Handle negative numeric values only when not matching a known flag?
		// Keep strict: negative numbers for flags like --start=-1 are parsed via = or value token.
		trimmed := strings.TrimLeft(arg, "-")
		if trimmed == "" {
			res.Positional = append(res.Positional, arg)
			continue
		}

		name := trimmed
		inlineVal := ""
		hasInline := false
		if eq := strings.IndexByte(trimmed, '='); eq >= 0 {
			name = trimmed[:eq]
			inlineVal = trimmed[eq+1:]
			hasInline = true
		}

		spec, ok := byName[name]
		if !ok {
			return nil, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("unknown flag: %s", arg),
				output.ExitInvalidArgs,
				false,
			)
		}
		if spec.Forbidden != "" {
			return nil, output.NewError(
				"INVALID_ARGUMENT",
				spec.Forbidden,
				output.ExitInvalidArgs,
				false,
			)
		}

		if !spec.TakesVal {
			val := true
			if hasInline {
				parsed, err := strconv.ParseBool(inlineVal)
				if err != nil {
					return nil, output.NewError(
						"INVALID_ARGUMENT",
						fmt.Sprintf("invalid boolean value %q for --%s", inlineVal, spec.Name),
						output.ExitInvalidArgs,
						false,
					)
				}
				val = parsed
			}
			res.SetFlags[spec.Name] = true
			switch spec.Name {
			case "json":
				res.Global.JSON = val
			case "help":
				res.Global.Help = val
			default:
				res.Bools[spec.Name] = val
			}
			continue
		}

		var val string
		if hasInline {
			val = inlineVal
		} else {
			if i+1 >= len(rawArgs) {
				return nil, output.NewError(
					"INVALID_ARGUMENT",
					fmt.Sprintf("flag --%s requires a value", spec.Name),
					output.ExitInvalidArgs,
					false,
				)
			}
			i++
			val = rawArgs[i]
		}

		res.SetFlags[spec.Name] = true
		switch spec.Name {
		case "port":
			p, err := strconv.Atoi(strings.TrimSpace(val))
			if err != nil || p < 1 || p > 65535 {
				return nil, output.NewError(
					"INVALID_ARGUMENT",
					fmt.Sprintf("invalid --port value %q: must be an integer between 1 and 65535", val),
					output.ExitInvalidArgs,
					false,
				)
			}
			res.Global.Port = p
			res.Global.PortSet = true
		case "config":
			res.Global.ConfigPath = val
		case "timeout":
			d, err := time.ParseDuration(strings.TrimSpace(val))
			if err != nil || d <= 0 {
				return nil, output.NewError(
					"INVALID_ARGUMENT",
					fmt.Sprintf("invalid --timeout value %q: expected a positive duration such as 15s", val),
					output.ExitInvalidArgs,
					false,
				)
			}
			res.Global.Timeout = d
		default:
			res.Values[spec.Name] = val
		}
	}

	return res, nil
}

// detectJSONIntent scans raw arguments before full parsing so argument errors still emit JSON when --json was requested.
func detectJSONIntent(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--json" || a == "-json" || a == "--json=true" || a == "-json=true" {
			return true
		}
	}
	return false
}
