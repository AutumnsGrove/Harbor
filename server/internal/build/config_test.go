package build

import (
	"reflect"
	"strings"
	"testing"
)

// env is a getenv stand-in backed by a map, so tests never touch the process
// environment or each other.
func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

// dockerEnv is the smallest .env that is valid in docker mode. Tests copy it and
// break one value at a time.
func dockerEnv() map[string]string {
	return map[string]string{
		EnvDeployment:   "docker",
		EnvDataDir:      "/data",
		EnvUpdateDir:    "/update-signal",
		EnvAllowedLogin: "autumn@grove.place",
		EnvAllowedHosts: "harbor.tailnet.ts.net,localhost,127.0.0.1",
	}
}

func TestLoadValid(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want Config
	}{
		{
			name: "docker with an explicit contract",
			env:  dockerEnv(),
			want: Config{
				Deployment:          DeploymentDocker,
				Port:                defaultPort,
				DataDir:             "/data",
				UpdateDir:           "/update-signal",
				AllowedLogin:        "autumn@grove.place",
				AllowedHosts:        []string{"harbor.tailnet.ts.net", "localhost", "127.0.0.1"},
				UID:                 defaultUID,
				GID:                 defaultGID,
				AIBudgetUSD:         defaultAIBudgetUSD,
				SimilarityThreshold: defaultSimilarityThreshold,
				DiskWarnPct:         defaultDiskWarnPct,
			},
		},
		{
			name: "docker reads the uid and gid the compose file passes",
			env: merged(dockerEnv(), map[string]string{
				EnvUID: "0",
				EnvGID: "1001",
			}),
			want: Config{
				Deployment:          DeploymentDocker,
				Port:                defaultPort,
				DataDir:             "/data",
				UpdateDir:           "/update-signal",
				AllowedLogin:        "autumn@grove.place",
				AllowedHosts:        []string{"harbor.tailnet.ts.net", "localhost", "127.0.0.1"},
				UID:                 0,
				GID:                 1001,
				AIBudgetUSD:         defaultAIBudgetUSD,
				SimilarityThreshold: defaultSimilarityThreshold,
				DiskWarnPct:         defaultDiskWarnPct,
			},
		},
		{
			name: "dev gets relative paths and localhost hosts",
			env: map[string]string{
				EnvDevNoAuth: "1",
			},
			want: Config{
				Deployment:          DeploymentDev,
				Port:                defaultPort,
				DataDir:             "data",
				UpdateDir:           "update-signal",
				AllowedHosts:        []string{"localhost", "127.0.0.1", "[::1]"},
				UID:                 defaultUID,
				GID:                 defaultGID,
				AIBudgetUSD:         defaultAIBudgetUSD,
				SimilarityThreshold: defaultSimilarityThreshold,
				DiskWarnPct:         defaultDiskWarnPct,
				DevNoAuth:           true,
			},
		},
		{
			name: "surrounding whitespace and case are forgiven",
			env: merged(dockerEnv(), map[string]string{
				EnvDeployment:   " Docker ",
				EnvPort:         " 9090 ",
				EnvAllowedLogin: "  Autumn@Grove.Place  ",
				EnvAllowedHosts: " Harbor.Tailnet.TS.NET , localhost ,, 127.0.0.1 , harbor.tailnet.ts.net ",
			}),
			want: Config{
				Deployment:          DeploymentDocker,
				Port:                9090,
				DataDir:             "/data",
				UpdateDir:           "/update-signal",
				AllowedLogin:        "Autumn@Grove.Place",
				AllowedHosts:        []string{"harbor.tailnet.ts.net", "localhost", "127.0.0.1"},
				UID:                 defaultUID,
				GID:                 defaultGID,
				AIBudgetUSD:         defaultAIBudgetUSD,
				SimilarityThreshold: defaultSimilarityThreshold,
				DiskWarnPct:         defaultDiskWarnPct,
			},
		},
		{
			name: "the worker and nova settings are carried, not interpreted",
			env: merged(dockerEnv(), map[string]string{
				EnvWorkerURL:        "https://harbor-worker.example.workers.dev",
				EnvWorkerToken:      "door-token",
				EnvOpenRouterAPIKey: "sk-or-test",
			}),
			want: Config{
				Deployment:          DeploymentDocker,
				Port:                defaultPort,
				DataDir:             "/data",
				UpdateDir:           "/update-signal",
				AllowedLogin:        "autumn@grove.place",
				AllowedHosts:        []string{"harbor.tailnet.ts.net", "localhost", "127.0.0.1"},
				UID:                 defaultUID,
				GID:                 defaultGID,
				AIBudgetUSD:         defaultAIBudgetUSD,
				SimilarityThreshold: defaultSimilarityThreshold,
				DiskWarnPct:         defaultDiskWarnPct,
				WorkerURL:           "https://harbor-worker.example.workers.dev",
				WorkerToken:         "door-token",
				OpenRouterAPIKey:    "sk-or-test",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Load(env(test.env))
			if err != nil {
				t.Fatalf("Load() error = %v, want nil", err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("Load() = %#v\nwant   %#v", got, test.want)
			}
		})
	}
}

func TestLoadGlimmer(t *testing.T) {
	got, err := Load(env(merged(dockerEnv(), map[string]string{
		EnvGlimmerURL:   " https://lepotato.taild95077.ts.net:8900/ ",
		EnvGlimmerToken: " harbor-test-token ",
	})))
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	if got.GlimmerURL != "https://lepotato.taild95077.ts.net:8900" {
		t.Errorf("GlimmerURL = %q, want the trailing slash trimmed", got.GlimmerURL)
	}
	if got.GlimmerToken != "harbor-test-token" {
		t.Errorf("GlimmerToken = %q, want the trimmed token", got.GlimmerToken)
	}
}

func TestLoadRejects(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{
			name: "docker without the data directory",
			env:  without(dockerEnv(), EnvDataDir),
			want: []string{EnvDataDir, "required"},
		},
		{
			name: "a budget that is not a number JSON can encode",
			env:  merged(dockerEnv(), map[string]string{EnvAIBudgetUSD: "NaN"}),
			want: []string{EnvAIBudgetUSD, "positive"},
		},
		{
			name: "an infinite budget",
			env:  merged(dockerEnv(), map[string]string{EnvAIBudgetUSD: "+Inf"}),
			want: []string{EnvAIBudgetUSD, "positive"},
		},
		{
			name: "a budget that is not a positive number",
			env:  merged(dockerEnv(), map[string]string{EnvAIBudgetUSD: "-3"}),
			want: []string{EnvAIBudgetUSD, "positive"},
		},
		{
			name: "docker with a relative data directory",
			env:  merged(dockerEnv(), map[string]string{EnvDataDir: "./data"}),
			want: []string{EnvDataDir, "absolute"},
		},
		{
			name: "docker without the update directory",
			env:  without(dockerEnv(), EnvUpdateDir),
			want: []string{EnvUpdateDir, "required"},
		},
		{
			name: "docker without a login",
			env:  without(dockerEnv(), EnvAllowedLogin),
			want: []string{EnvAllowedLogin, "required"},
		},
		{
			name: "docker without a host allowlist",
			env:  without(dockerEnv(), EnvAllowedHosts),
			want: []string{EnvAllowedHosts, "required"},
		},
		{
			name: "dev without a login",
			env:  map[string]string{},
			want: []string{EnvAllowedLogin, "required"},
		},
		{
			name: "the dev auth bypass on the potato",
			env:  merged(dockerEnv(), map[string]string{EnvDevNoAuth: "true"}),
			want: []string{EnvDevNoAuth, "must not be set"},
		},
		{
			name: "an unknown deployment",
			env:  merged(dockerEnv(), map[string]string{EnvDeployment: "kubernetes"}),
			want: []string{EnvDeployment, "unknown deployment"},
		},
		{
			name: "a port that is not a number",
			env:  merged(dockerEnv(), map[string]string{EnvPort: "eighty"}),
			want: []string{EnvPort, "not a number"},
		},
		{
			name: "a port out of range",
			env:  merged(dockerEnv(), map[string]string{EnvPort: "70000"}),
			want: []string{EnvPort, "out of range"},
		},
		{
			name: "port zero",
			env:  merged(dockerEnv(), map[string]string{EnvPort: "0"}),
			want: []string{EnvPort, "out of range"},
		},
		{
			name: "a negative uid",
			env:  merged(dockerEnv(), map[string]string{EnvUID: "-1"}),
			want: []string{EnvUID, "out of range"},
		},
		{
			name: "docker without the loopback the healthcheck uses",
			env:  merged(dockerEnv(), map[string]string{EnvAllowedHosts: "harbor.tailnet.ts.net,localhost"}),
			want: []string{EnvAllowedHosts, "127.0.0.1"},
		},
		{
			name: "a host allowlist entry with a scheme",
			env:  merged(dockerEnv(), map[string]string{EnvAllowedHosts: "https://harbor.tailnet.ts.net"}),
			want: []string{EnvAllowedHosts, "is a URL"},
		},
		{
			name: "a host allowlist entry with a port",
			env:  merged(dockerEnv(), map[string]string{EnvAllowedHosts: "localhost:8897"}),
			want: []string{EnvAllowedHosts, "host:port"},
		},
		{
			name: "a login that is a display name",
			env:  merged(dockerEnv(), map[string]string{EnvAllowedLogin: "Autumn Brown"}),
			want: []string{EnvAllowedLogin, "not a Tailscale login"},
		},
		{
			name: "every problem is reported at once",
			env: map[string]string{
				EnvDeployment:   "docker",
				EnvAllowedLogin: "autumn@grove.place",
			},
			want: []string{EnvDataDir, EnvUpdateDir, EnvAllowedHosts},
		},
		{
			name: "a Glimmer address that is not a URL",
			env:  merged(dockerEnv(), map[string]string{EnvGlimmerURL: "lepotato", EnvGlimmerToken: "test"}),
			want: []string{EnvGlimmerURL, "http or https"},
		},
		{
			name: "a Glimmer address with credentials in it",
			env:  merged(dockerEnv(), map[string]string{EnvGlimmerURL: "https://user:pass@glimmer.example", EnvGlimmerToken: "test"}),
			want: []string{EnvGlimmerURL, "no credentials"},
		},
		{
			name: "a Glimmer address without its token",
			env:  merged(dockerEnv(), map[string]string{EnvGlimmerURL: "https://glimmer.example"}),
			want: []string{EnvGlimmerURL, EnvGlimmerToken},
		},
		{
			name: "a Glimmer token without an address",
			env:  merged(dockerEnv(), map[string]string{EnvGlimmerToken: "test"}),
			want: []string{EnvGlimmerToken, EnvGlimmerURL},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Load(env(test.env))
			if err == nil {
				t.Fatal("Load() error = nil, want a rejection")
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Load() error = %q, want it to mention %q", err, want)
				}
			}
		})
	}
}

func TestHealthURL(t *testing.T) {
	tests := []struct {
		name    string
		port    string
		want    string
		wantErr bool
	}{
		{name: "default port", want: "http://127.0.0.1:8080/healthz"},
		{name: "the port the container publishes", port: "8897", want: "http://127.0.0.1:8897/healthz"},
		{name: "a bad port is not guessed", port: "eighty", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := HealthURL(env(map[string]string{EnvPort: test.port}))
			if test.wantErr {
				if err == nil {
					t.Fatalf("HealthURL(%q) error = nil, want a rejection", test.port)
				}
				return
			}
			if err != nil {
				t.Fatalf("HealthURL(%q) error = %v", test.port, err)
			}
			if got != test.want {
				t.Errorf("HealthURL(%q) = %q, want %q", test.port, got, test.want)
			}
		})
	}
}

func TestParseBool(t *testing.T) {
	trueCases := []string{"1", "true", "TRUE", " yes ", "on"}
	falseCases := []string{"", "0", "false", "no", "off"}

	for _, raw := range trueCases {
		got, err := parseBool(raw)
		if err != nil || !got {
			t.Errorf("parseBool(%q) = %v, %v; want true, nil", raw, got, err)
		}
	}
	for _, raw := range falseCases {
		got, err := parseBool(raw)
		if err != nil || got {
			t.Errorf("parseBool(%q) = %v, %v; want false, nil", raw, got, err)
		}
	}
	if _, err := parseBool("maybe"); err == nil {
		t.Error("parseBool(\"maybe\") error = nil, want a rejection")
	}
}

func merged(base, overrides map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(overrides))
	for key, value := range base {
		out[key] = value
	}
	for key, value := range overrides {
		out[key] = value
	}
	return out
}

func without(base map[string]string, key string) map[string]string {
	out := merged(base, nil)
	delete(out, key)
	return out
}

// The budget is only a denominator for Settings → AI usage, so it defaults and
// is carried rather than validated against anything else.
func TestLoadAIBudget(t *testing.T) {
	cfg, err := Load(env(merged(dockerEnv(), map[string]string{EnvAIBudgetUSD: "12.50"})))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AIBudgetUSD != 12.5 {
		t.Errorf("AIBudgetUSD = %v, want 12.5", cfg.AIBudgetUSD)
	}

	cfg, err = Load(env(dockerEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AIBudgetUSD != defaultAIBudgetUSD {
		t.Errorf("AIBudgetUSD = %v, want the %v default", cfg.AIBudgetUSD, defaultAIBudgetUSD)
	}
}

// The similarity threshold is the one number a similar_to_item Space depends
// on, so a bad value is refused at boot rather than discovered as a Space that
// matches the wrong things.
func TestLoadSimilarityThreshold(t *testing.T) {
	cfg, err := Load(env(merged(dockerEnv(), map[string]string{EnvSimilarity: "0.8"})))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SimilarityThreshold != 0.8 {
		t.Errorf("SimilarityThreshold = %v, want 0.8", cfg.SimilarityThreshold)
	}
	for _, bad := range []string{"0", "-0.2", "1.5", "NaN", "high"} {
		if _, err := Load(env(merged(dockerEnv(), map[string]string{EnvSimilarity: bad}))); err == nil {
			t.Errorf("%s=%q was accepted", EnvSimilarity, bad)
		}
	}
}

// The storage guardrail threshold is configurable and validated at boot: a
// zero or over-100 percentage would either warn on every page or never warn.
func TestLoadDiskWarnPct(t *testing.T) {
	cfg, err := Load(env(merged(dockerEnv(), map[string]string{EnvDiskWarnPct: "90"})))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DiskWarnPct != 90 {
		t.Errorf("DiskWarnPct = %d, want 90", cfg.DiskWarnPct)
	}
	unset, err := Load(env(dockerEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if unset.DiskWarnPct != defaultDiskWarnPct {
		t.Errorf("DiskWarnPct = %d, want the %d default", unset.DiskWarnPct, defaultDiskWarnPct)
	}
	for _, bad := range []string{"0", "101", "-5", "eighty"} {
		if _, err := Load(env(merged(dockerEnv(), map[string]string{EnvDiskWarnPct: bad}))); err == nil {
			t.Errorf("%s=%q was accepted", EnvDiskWarnPct, bad)
		}
	}
}

// HARBOR_TRANSCRIPT_LANG is one comma list in preference order; a bad code is
// refused at boot. Unset leaves the config nil so the fetcher's default (en)
// applies.
func TestLoadTranscriptLang(t *testing.T) {
	cfg, err := Load(env(dockerEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TranscriptLang != nil {
		t.Errorf("TranscriptLang = %v, want nil when the env is unset", cfg.TranscriptLang)
	}

	cfg, err = Load(env(merged(dockerEnv(), map[string]string{EnvTranscriptLang: " EN , en-US,de "})))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{"en", "en-us", "de"}
	if !reflect.DeepEqual(cfg.TranscriptLang, want) {
		t.Errorf("TranscriptLang = %v, want %v", cfg.TranscriptLang, want)
	}
	for _, bad := range []string{"en;rm", "en,", "english language", ","} {
		if _, err := Load(env(merged(dockerEnv(), map[string]string{EnvTranscriptLang: bad}))); err == nil {
			t.Errorf("%s=%q was accepted", EnvTranscriptLang, bad)
		}
	}
}

func TestLoadR2Host(t *testing.T) {
	got, err := Load(env(merged(dockerEnv(), map[string]string{
		EnvR2Host: " ABC123.R2.CloudflareStorage.com ",
	})))
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	if got.R2Host != "abc123.r2.cloudflarestorage.com" {
		t.Errorf("R2Host = %q, want the lowercased host", got.R2Host)
	}

	for _, bad := range []string{
		"https://abc123.r2.cloudflarestorage.com",
		"abc123.r2.cloudflarestorage.com/path",
		"abc123.r2.cloudflarestorage.com:443",
		"*.r2.cloudflarestorage.com",
		"localhost",
		"-bad.example.com",
		"bad_.example.com",
		"::1",
	} {
		t.Run(bad, func(t *testing.T) {
			_, err := Load(env(merged(dockerEnv(), map[string]string{EnvR2Host: bad})))
			if err == nil {
				t.Fatalf("Load(%s=%q) succeeded, want an error", EnvR2Host, bad)
			}
			if !strings.Contains(err.Error(), EnvR2Host) {
				t.Errorf("error = %v, want it to name %s", err, EnvR2Host)
			}
		})
	}
}
