package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kaii9/sift-cli/internal/output"
)

func mapEnv(kv map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := kv[k]
		return v, ok
	}
}

func TestLoadFromRestrictedConfigFile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port": 18787, "token": "my-secret-token-12345"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, cerr := Load(Options{
		ConfigPath: cfgPath,
		LookupEnv:  mapEnv(nil),
	})
	if cerr != nil {
		t.Fatalf("Load failed: %v", cerr)
	}
	if cfg.Host != FixedLoopbackHost || cfg.Port != 18787 || cfg.Token != "my-secret-token-12345" || cfg.TokenSource != "config_file" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.Endpoint() != "http://127.0.0.1:18787" {
		t.Fatalf("unexpected endpoint: %s", cfg.Endpoint())
	}
}

func TestLoadRejectsInsecurePermissionsOnUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits not enforced on Windows")
	}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port": 8787, "token": "tok-secret"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	_, cerr := Load(Options{
		ConfigPath: cfgPath,
		LookupEnv:  mapEnv(nil),
	})
	if cerr == nil || cerr.Code != "INSECURE_CONFIG" || cerr.ExitCode != output.ExitConnectionOrAuth {
		t.Fatalf("expected INSECURE_CONFIG (exit 3), got %+v", cerr)
	}
	if strings.Contains(cerr.Message, "tok-secret") {
		t.Fatalf("token leaked in error message: %s", cerr.Message)
	}
}

func TestLoadRejectsNonLoopbackHost(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"host":"192.168.1.2","port":8787,"token":"tok"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, cerr := Load(Options{ConfigPath: cfgPath, LookupEnv: mapEnv(nil)})
	if cerr == nil || cerr.Code != "INVALID_CONFIG" || cerr.ExitCode != output.ExitInvalidArgs {
		t.Fatalf("expected INVALID_CONFIG for non-loopback host, got %+v", cerr)
	}

	_, cerr = Load(Options{
		LookupEnv: mapEnv(map[string]string{
			"SIFT_HOST":  "example.com",
			"SIFT_TOKEN": "tok",
		}),
	})
	if cerr == nil || cerr.Code != "INVALID_CONFIG" || cerr.ExitCode != output.ExitInvalidArgs {
		t.Fatalf("expected INVALID_CONFIG for SIFT_HOST, got %+v", cerr)
	}
}

func TestLoadEnvInjectionAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port": 9000, "token": "file-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, cerr := Load(Options{
		ConfigPath: cfgPath,
		Port:       9100,
		PortSet:    true,
		LookupEnv: mapEnv(map[string]string{
			"SIFT_PORT":  "9050",
			"SIFT_TOKEN": "env-token",
		}),
	})
	if cerr != nil {
		t.Fatalf("Load failed: %v", cerr)
	}
	if cfg.Port != 9100 || cfg.Token != "env-token" || cfg.TokenSource != "env" {
		t.Fatalf("unexpected precedence result: %+v", cfg)
	}
}

func TestLoadMissingToken(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port": 8787}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, cerr := Load(Options{
		ConfigPath: cfgPath,
		LookupEnv:  mapEnv(nil),
	})
	if cerr == nil || cerr.Code != "TOKEN_MISSING" || cerr.ExitCode != output.ExitConnectionOrAuth {
		t.Fatalf("expected TOKEN_MISSING (exit 3), got %+v", cerr)
	}
}
