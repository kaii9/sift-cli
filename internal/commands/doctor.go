package commands

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/kaii9/sift-cli/internal/config"
	"github.com/kaii9/sift-cli/internal/engine"
	"github.com/kaii9/sift-cli/internal/output"
	"github.com/kaii9/sift-cli/internal/version"
)

// DoctorCloudSummary exposes non-PII cloud sync readiness in `sift-cli doctor --json` (Sift v2.8.2+).
type DoctorCloudSummary struct {
	Enabled           bool     `json:"enabled"`
	KeepLocal         bool     `json:"keepLocal"`
	Ready             bool     `json:"ready"`
	SupportsDir       bool     `json:"supportsDir"`
	SelectedProviders []string `json:"selectedProviders"`
	ReadyProviders    []string `json:"readyProviders"`
	ActiveJobs        int      `json:"activeJobs"`
}

// DoctorData is the structured JSON payload for `sift-cli doctor --json`.
type DoctorData struct {
	ClientVersion   string                     `json:"clientVersion"`
	ProtocolVersion int                        `json:"protocolVersion"`
	EngineVersion   string                     `json:"engineVersion"`
	Endpoint        string                     `json:"endpoint"`
	Connected       bool                       `json:"connected"`
	Authenticated   bool                       `json:"authenticated"`
	TokenSource     string                     `json:"tokenSource"`
	Capabilities    *engine.EngineCapabilities `json:"capabilities,omitempty"`
	EngineSettings  *engine.EngineSettings     `json:"engineSettings,omitempty"`
	Cloud           *DoctorCloudSummary        `json:"cloud,omitempty"`
}

func (a *App) runDoctor(ctx context.Context, rawArgs []string) int {
	parsed, perr := parseCommandArgs(rawArgs, nil)
	if perr != nil {
		return a.fail(detectJSONIntent(rawArgs), perr)
	}
	if parsed.Global.Help {
		_, _ = io.WriteString(a.Stdout, doctorUsage)
		return output.ExitOK
	}
	if len(parsed.Positional) > 0 {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			fmt.Sprintf("doctor accepts no positional arguments, got %d", len(parsed.Positional)),
			output.ExitInvalidArgs,
			false,
		))
	}

	cfg, cerr := a.loadConfig(parsed.Global)
	if cerr != nil {
		return a.fail(parsed.Global.JSON, cerr)
	}
	client := a.newClient(cfg, parsed.Global.Timeout)

	engineVer, rerr := client.Ping(ctx)
	if rerr != nil {
		return a.fail(parsed.Global.JSON, rerr, cfg.Token)
	}

	var capsPtr *engine.EngineCapabilities
	if caps, ok, cerr := client.Capabilities(ctx); cerr == nil && ok {
		capsPtr = &caps
	}
	var settingsPtr *engine.EngineSettings
	if st, ok, serr := client.SafeSettings(ctx); serr == nil && ok {
		settingsPtr = &st
	}
	var cloudPtr *DoctorCloudSummary
	if cs, ok, clErr := client.CloudStatus(ctx); clErr == nil && ok {
		activeJobs := 0
		for _, j := range cs.Jobs {
			if j.Status == "queued" || j.Status == "running" {
				activeJobs++
			}
		}
		cloudPtr = &DoctorCloudSummary{
			Enabled:           cs.Enabled,
			KeepLocal:         cs.KeepLocal,
			Ready:             cs.Ready,
			SupportsDir:       cs.SupportsDir,
			SelectedProviders: cs.SelectedProviders,
			ReadyProviders:    cs.ReadyProviders,
			ActiveJobs:        activeJobs,
		}
	}

	data := DoctorData{
		ClientVersion:   version.ClientVersion,
		ProtocolVersion: version.ProtocolVersion,
		EngineVersion:   engineVer,
		Endpoint:        cfg.Endpoint(),
		Connected:       true,
		Authenticated:   true,
		TokenSource:     cfg.TokenSource,
		Capabilities:    capsPtr,
		EngineSettings:  settingsPtr,
		Cloud:           cloudPtr,
	}

	if parsed.Global.JSON {
		_ = output.WriteSuccessJSON(a.Stdout, data, nil, cfg.Token)
		return output.ExitOK
	}

	_, _ = fmt.Fprintf(a.Stdout, "Sift CLI %s (protocol v%d)\n", data.ClientVersion, data.ProtocolVersion)
	_, _ = fmt.Fprintf(a.Stdout, "Engine: %s (%s)\n", data.EngineVersion, data.Endpoint)
	_, _ = fmt.Fprintf(a.Stdout, "Status: connected & authenticated (token source: %s)\n", data.TokenSource)
	if data.EngineSettings != nil {
		speedLabel := "unlimited"
		if data.EngineSettings.SpeedLimitKBPS > 0 {
			speedLabel = fmt.Sprintf("%d KB/s", data.EngineSettings.SpeedLimitKBPS)
		}
		_, _ = fmt.Fprintf(a.Stdout, "Settings: maxConcurrent=%d, speedLimit=%s", data.EngineSettings.MaxConcurrent, speedLabel)
		if data.EngineSettings.FilenameTemplate != "" {
			_, _ = fmt.Fprintf(a.Stdout, ", naming=%s", data.EngineSettings.FilenameTemplate)
		}
		if data.EngineSettings.Subfolder != "" {
			_, _ = fmt.Fprintf(a.Stdout, ", subfolder=%s", data.EngineSettings.Subfolder)
		}
		_, _ = fmt.Fprintln(a.Stdout)
	}
	if data.Cloud != nil {
		_, _ = fmt.Fprintf(a.Stdout, "Cloud: enabled=%v, ready=%v, readyProviders=%v, keepLocal=%v, activeJobs=%d\n",
			data.Cloud.Enabled, data.Cloud.Ready, data.Cloud.ReadyProviders, data.Cloud.KeepLocal, data.Cloud.ActiveJobs)
	}
	return output.ExitOK
}

// VersionData is the structured JSON payload for `sift-cli version --json`.
type VersionData struct {
	ClientVersion            string `json:"clientVersion"`
	ProtocolVersion          int    `json:"protocolVersion"`
	MinEngineVersion         string `json:"minEngineVersion"`
	RecommendedEngineVersion string `json:"recommendedEngineVersion"`
	Commit                   string `json:"commit"`
	BuildDate                string `json:"buildDate"`
}

func (a *App) runVersion(rawArgs []string) int {
	parsed, perr := parseCommandArgs(rawArgs, nil)
	if perr != nil {
		return a.fail(detectJSONIntent(rawArgs), perr)
	}
	data := VersionData{
		ClientVersion:            version.ClientVersion,
		ProtocolVersion:          version.ProtocolVersion,
		MinEngineVersion:         version.MinEngineVersion,
		RecommendedEngineVersion: version.RecommendedEngineVersion,
		Commit:                   version.Commit,
		BuildDate:                version.BuildDate,
	}
	if parsed.Global.JSON {
		_ = output.WriteSuccessJSON(a.Stdout, data, nil)
		return output.ExitOK
	}
	_, _ = fmt.Fprintf(a.Stdout, "sift-cli %s (protocol v%d, min engine %s, recommended %s, commit %s)\n",
		data.ClientVersion, data.ProtocolVersion, data.MinEngineVersion, data.RecommendedEngineVersion, data.Commit)
	return output.ExitOK
}

func (a *App) loadConfig(g GlobalFlags) (config.Config, *output.CLIError) {
	return config.Load(config.Options{
		ConfigPath: g.ConfigPath,
		Port:       g.Port,
		PortSet:    g.PortSet,
		LookupEnv:  a.LookupEnv,
	})
}

func (a *App) newClient(cfg config.Config, timeoutOverride time.Duration) *engine.Client {
	t := timeoutOverride
	if t <= 0 {
		t = engine.DefaultRPCTimeout
	}
	if a.Transport != nil {
		return engine.NewClientWithTransport(cfg, a.Transport, t)
	}
	return engine.NewClient(cfg, t)
}

const doctorUsage = `Usage: sift-cli doctor [flags]

Check local Sift Engine connectivity, authentication, and protocol compatibility.
Read-only: never modifies Sift settings.

Flags:
  --json             Output a single structured JSON object
  --port <int>       Override local loopback port (default: 8787)
  --config <path>    Path to config JSON file (default: OS user config dir)
  --timeout <dur>    RPC timeout (default: 15s)
  -h, --help         Show this help
`
