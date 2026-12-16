package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/kaii9/sift-cli/internal/output"
)

const (
	// FixedLoopbackHost is the only host v1 CLI will ever contact.
	FixedLoopbackHost = "127.0.0.1"
	DefaultPort       = 8787
)

// Config holds validated local connection parameters for Sift Engine.
type Config struct {
	Host        string
	Port        int
	Token       string
	TokenSource string // "config_file" | "env" | "none"
	ConfigPath  string
}

// Endpoint returns the fixed loopback HTTP base URL.
func (c Config) Endpoint() string {
	return fmt.Sprintf("http://%s:%d", FixedLoopbackHost, c.Port)
}

// Options contains CLI flag overrides passed into Load.
type Options struct {
	ConfigPath string
	Port       int // 0 means unset
	PortSet    bool
	// LookupEnv defaults to os.LookupEnv if nil (injectable for tests).
	LookupEnv func(string) (string, bool)
	// SkipPermCheck is only for Windows; on Unix restricted permissions are enforced.
	SkipPermCheck bool
}

type fileSchema struct {
	Host  string `json:"host,omitempty"`
	Port  int    `json:"port,omitempty"`
	Token string `json:"token,omitempty"`
}

// DefaultConfigPath returns the primary OS-appropriate path for sift-cli config.json.
func DefaultConfigPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(base) == "" {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", fmt.Errorf("cannot locate user config directory: %w", herr)
		}
		return filepath.Join(home, ".config", "sift-cli", "config.json"), nil
	}
	return filepath.Join(base, "sift-cli", "config.json"), nil
}

// fallbackConfigPath checks ~/.config/sift-cli/config.json on Unix if UserConfigDir differs (e.g. macOS).
func fallbackConfigPath() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".config", "sift-cli", "config.json")
}

// Load resolves local loopback host, port, and token without ever accepting a token CLI flag.
func Load(opts Options) (Config, *output.CLIError) {
	lookupEnv := opts.LookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}

	// Reject any attempt to redirect CLI away from 127.0.0.1 via environment variable.
	if envHost, ok := lookupEnv("SIFT_HOST"); ok && strings.TrimSpace(envHost) != "" {
		if strings.TrimSpace(envHost) != FixedLoopbackHost {
			return Config{}, output.NewError(
				"INVALID_CONFIG",
				fmt.Sprintf("SIFT_HOST must be %s in v1; remote hosts are not allowed", FixedLoopbackHost),
				output.ExitInvalidArgs,
				false,
			)
		}
	}

	envToken, hasEnvToken := lookupEnv("SIFT_TOKEN")
	envToken = strings.TrimSpace(envToken)
	if envToken == "" {
		hasEnvToken = false
	}

	envPortStr, hasEnvPort := lookupEnv("SIFT_PORT")
	envPortStr = strings.TrimSpace(envPortStr)
	var envPort int
	if hasEnvPort && envPortStr != "" {
		p, err := strconv.Atoi(envPortStr)
		if err != nil || p < 1 || p > 65535 {
			return Config{}, output.NewError(
				"INVALID_CONFIG",
				fmt.Sprintf("invalid SIFT_PORT %q: must be an integer between 1 and 65535", envPortStr),
				output.ExitInvalidArgs,
				false,
			)
		}
		envPort = p
	} else {
		hasEnvPort = false
	}

	if opts.PortSet && (opts.Port < 1 || opts.Port > 65535) {
		return Config{}, output.NewError(
			"INVALID_ARGUMENT",
			fmt.Sprintf("invalid --port %d: must be between 1 and 65535", opts.Port),
			output.ExitInvalidArgs,
			false,
		)
	}

	explicitCfg := strings.TrimSpace(opts.ConfigPath)
	if explicitCfg == "" {
		if envCfg, ok := lookupEnv("SIFT_CONFIG"); ok && strings.TrimSpace(envCfg) != "" {
			explicitCfg = strings.TrimSpace(envCfg)
		}
	}

	cfg := Config{
		Host:        FixedLoopbackHost,
		Port:        DefaultPort,
		TokenSource: "none",
	}

	// Determine whether we need to read a config file:
	// - Always read if --config / SIFT_CONFIG is explicitly specified.
	// - Otherwise skip touching user's default config file when BOTH token and port are supplied explicitly via env/flags.
	shouldReadDefault := explicitCfg == "" && !(hasEnvToken && (opts.PortSet || hasEnvPort))

	var targetPath string
	var mustExist bool
	if explicitCfg != "" {
		targetPath = explicitCfg
		mustExist = true
	} else if shouldReadDefault {
		primary, err := DefaultConfigPath()
		if err == nil {
			if _, serr := os.Stat(primary); serr == nil {
				targetPath = primary
			} else if fb := fallbackConfigPath(); fb != "" && fb != primary {
				if _, fserr := os.Stat(fb); fserr == nil {
					targetPath = fb
				} else {
					targetPath = primary
				}
			} else {
				targetPath = primary
			}
		}
	}

	if targetPath != "" {
		cfg.ConfigPath = targetPath
		fs, ferr := readConfigFile(targetPath, mustExist, opts.SkipPermCheck)
		if ferr != nil {
			return Config{}, ferr
		}
		if fs != nil {
			if strings.TrimSpace(fs.Host) != "" && strings.TrimSpace(fs.Host) != FixedLoopbackHost {
				return Config{}, output.NewError(
					"INVALID_CONFIG",
					fmt.Sprintf("config host must be %s in v1; remote hosts are not allowed", FixedLoopbackHost),
					output.ExitInvalidArgs,
					false,
				)
			}
			if fs.Port != 0 {
				if fs.Port < 1 || fs.Port > 65535 {
					return Config{}, output.NewError(
						"INVALID_CONFIG",
						fmt.Sprintf("invalid port %d in config file: must be between 1 and 65535", fs.Port),
						output.ExitInvalidArgs,
						false,
					)
				}
				cfg.Port = fs.Port
			}
			if tok := strings.TrimSpace(fs.Token); tok != "" {
				cfg.Token = tok
				cfg.TokenSource = "config_file"
			}
		}
	}

	// Apply env / flag precedence for port and env injection for token.
	if hasEnvPort {
		cfg.Port = envPort
	}
	if opts.PortSet {
		cfg.Port = opts.Port
	}
	if hasEnvToken {
		cfg.Token = envToken
		cfg.TokenSource = "env"
	}

	if cfg.Token == "" {
		hintPath := cfg.ConfigPath
		if hintPath == "" {
			if p, err := DefaultConfigPath(); err == nil {
				hintPath = p
			}
		}
		msg := "missing local access token; configure it in a restricted (0600) config file or set SIFT_TOKEN"
		if hintPath != "" {
			msg = fmt.Sprintf("missing local access token; create %s (chmod 600) with {\"port\":%d,\"token\":\"<local-token>\"} or set SIFT_TOKEN", hintPath, cfg.Port)
		}
		return Config{}, output.NewError(
			"TOKEN_MISSING",
			msg,
			output.ExitConnectionOrAuth,
			false,
		)
	}

	return cfg, nil
}

func readConfigFile(path string, mustExist, skipPermCheck bool) (*fileSchema, *output.CLIError) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !mustExist {
			return nil, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil, output.NewError(
				"INVALID_CONFIG",
				fmt.Sprintf("config file not found: %s", path),
				output.ExitInvalidArgs,
				false,
			)
		}
		return nil, output.NewError(
			"INVALID_CONFIG",
			fmt.Sprintf("cannot access config file %s: %v", path, err),
			output.ExitInvalidArgs,
			false,
		)
	}
	if info.IsDir() {
		return nil, output.NewError(
			"INVALID_CONFIG",
			fmt.Sprintf("config path is a directory, expected a JSON file: %s", path),
			output.ExitInvalidArgs,
			false,
		)
	}
	if runtime.GOOS != "windows" && !skipPermCheck {
		perm := info.Mode().Perm()
		if perm&0o077 != 0 {
			return nil, output.NewError(
				"INSECURE_CONFIG",
				fmt.Sprintf("config file %s has overly broad permissions (%#o); restrict it with: chmod 600 %q", path, perm, path),
				output.ExitConnectionOrAuth,
				false,
			)
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, output.NewError(
			"INVALID_CONFIG",
			fmt.Sprintf("cannot read config file %s: %v", path, err),
			output.ExitInvalidArgs,
			false,
		)
	}

	var parsed fileSchema
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&parsed); err != nil {
		return nil, output.NewError(
			"INVALID_CONFIG",
			fmt.Sprintf("invalid JSON in config file %s: %v", path, err),
			output.ExitInvalidArgs,
			false,
		)
	}
	return &parsed, nil
}
