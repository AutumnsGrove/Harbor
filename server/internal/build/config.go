package build

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

// Deployment says where the binary is running. It changes which values have
// defaults, not which checks run: the Host check and the identity lock are the
// same in both modes (design.md §3).
type Deployment string

const (
	// DeploymentDev is a developer's machine. Relative paths are fine and the
	// identity lock may be switched off with HARBOR_DEV_NO_AUTH.
	DeploymentDev Deployment = "dev"
	// DeploymentDocker is the potato. Every path must be absolute, because the
	// root filesystem is read-only, and the identity lock cannot be disabled.
	DeploymentDocker Deployment = "docker"
)

// Environment variable names. They are constants so tests, docs and .env.example
// cannot drift from the parser.
const (
	EnvDeployment       = "HARBOR_DEPLOYMENT"
	EnvPort             = "HARBOR_PORT"
	EnvDataDir          = "HARBOR_DATA_DIR"
	EnvUpdateDir        = "HARBOR_UPDATE_DIR"
	EnvAllowedLogin     = "HARBOR_ALLOWED_LOGIN"
	EnvAllowedHosts     = "HARBOR_ALLOWED_HOSTS"
	EnvUID              = "HARBOR_UID"
	EnvGID              = "HARBOR_GID"
	EnvDevNoAuth        = "HARBOR_DEV_NO_AUTH"
	EnvWorkerURL        = "HARBOR_WORKER_URL"
	EnvWorkerToken      = "HARBOR_WORKER_TOKEN"
	EnvOpenRouterAPIKey = "OPENROUTER_API_KEY"
	EnvAIBudgetUSD      = "HARBOR_AI_BUDGET_USD"
	EnvSimilarity       = "HARBOR_SIMILARITY_THRESHOLD"
	EnvTranscriptLang   = "HARBOR_TRANSCRIPT_LANG"
	EnvTavilyAPIKey     = "TAVILY_API_KEY"
	EnvGlimmerURL       = "HARBOR_GLIMMER_URL"
	EnvGlimmerToken     = "HARBOR_GLIMMER_TOKEN"
	EnvR2Host           = "HARBOR_R2_HOST"
	EnvDiskWarnPct      = "HARBOR_DISK_WARN_PCT"
)

// Dev defaults. They are the only defaults: docker mode insists on being told
// every path and host, which is what makes a misconfigured potato fail at boot
// instead of at the first request.
const (
	defaultPort = 8080
	defaultUID  = 1000
	defaultGID  = 1000

	devDataDir      = "./data"
	devUpdateDir    = "./update-signal"
	devAllowedHosts = "localhost,127.0.0.1,[::1]"

	// defaultAIBudgetUSD is the monthly OpenRouter budget on the key. It is only
	// a denominator for the Settings → AI usage bar, never a limit Harbor
	// enforces: the provider does that (issue #52).
	defaultAIBudgetUSD = 5

	// defaultSimilarityThreshold matches spaces.SimilarityThreshold; it is
	// repeated here because build owns the environment contract and does not
	// import feature packages.
	defaultSimilarityThreshold = 0.75

	// defaultDiskWarnPct is the disk-usage percentage that turns on the storage
	// guardrail warning on Settings → Status. It only warns; a save is never
	// refused because of the disk (plans/12).
	defaultDiskWarnPct = 85
)

// Config is the whole environment contract of the binary (design.md §3). Load
// resolves every default and rejects every value the rest of the program would
// otherwise have to defend against.
type Config struct {
	Deployment   Deployment
	Port         int
	DataDir      string
	UpdateDir    string
	AllowedLogin string
	AllowedHosts []string
	UID          int
	GID          int

	// DevNoAuth turns the identity lock off. It exists so `make dev` does not
	// need a Tailscale header; Load refuses it in docker mode.
	DevNoAuth bool

	// Parsed now, used from phase 1 (Worker) and phase 3 (Nova). They are
	// checked for shape only, so a typo in .env fails at boot rather than at the
	// first save that needs them.
	WorkerURL        string
	WorkerToken      string
	OpenRouterAPIKey string

	// TavilyAPIKey is the Extract API key phase 7 uses to read a video's
	// transcript. Empty is allowed: transcript fetches report an error state
	// on the item and the rest of the save is unaffected.
	TavilyAPIKey string

	// AIBudgetUSD is what the key is allowed to spend in a calendar month. The
	// usage panel divides by it; nothing here refuses a call.
	AIBudgetUSD float64

	// SimilarityThreshold is the cosine a similar_to_item candidate must reach.
	// Config and not UI, so a Space keeps its meaning over time.
	SimilarityThreshold float64

	// TranscriptLang is the preferred caption languages for phase 7, in order
	// (HARBOR_TRANSCRIPT_LANG, comma list). Nil means the fetcher's own default
	// (en) — kept nil so the rest of the config compares unchanged.
	TranscriptLang []string

	// GlimmerURL and GlimmerToken turn on the reader's Listen control: the
	// base address of the Glimmer instance and the bearer token for its
	// service-consumer door (HARBOR_GLIMMER_URL, HARBOR_GLIMMER_TOKEN). Both
	// empty means no Listen control and the reader is unchanged.
	GlimmerURL   string
	GlimmerToken string

	// R2Host is the R2 origin's hostname for presigned archive links
	// (HARBOR_R2_HOST, e.g. <account>.r2.cloudflarestorage.com). Empty keeps
	// the strict same-origin CSP; set, exactly this https host is added to
	// img-src and frame-src so screenshots and the sandboxed archive iframe
	// can load from R2 (design.md §11).
	R2Host string

	// DiskWarnPct is the filesystem-used percentage at which Settings → Status
	// shows the storage guardrail warning (HARBOR_DISK_WARN_PCT, 1–100, default
	// 85). The UI warns; the server never blocks a save on the disk.
	DiskWarnPct int
}

// Secrets lists every credential this config carries, for the log handler to
// redact. One place, so a token added to Config later is not left out of the
// redaction list by omission.
func (c Config) Secrets() []string {
	return []string{c.WorkerToken, c.OpenRouterAPIKey, c.TavilyAPIKey, c.GlimmerToken}
}

// Load builds a Config from getenv: os.Getenv in main, a map lookup in tests.
// Every problem is reported at once, because a container that refuses to boot
// should not make the operator find its mistakes one restart at a time.
func Load(getenv func(string) string) (Config, error) {
	var problems []error
	reject := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf(format, args...))
	}

	deployment, err := parseDeployment(getenv(EnvDeployment))
	if err != nil {
		reject("%v", err)
	}

	port, err := parseInt(getenv(EnvPort), defaultPort, 1, 65535)
	if err != nil {
		reject("%s: %v", EnvPort, err)
	}
	uid, err := parseInt(getenv(EnvUID), defaultUID, 0, 1<<31-1)
	if err != nil {
		reject("%s: %v", EnvUID, err)
	}
	gid, err := parseInt(getenv(EnvGID), defaultGID, 0, 1<<31-1)
	if err != nil {
		reject("%s: %v", EnvGID, err)
	}
	devNoAuth, err := parseBool(getenv(EnvDevNoAuth))
	if err != nil {
		reject("%s: %v", EnvDevNoAuth, err)
	}

	dataDir, err := requirePath(getenv(EnvDataDir), devDataDir, deployment, EnvDataDir)
	if err != nil {
		reject("%v", err)
	}
	updateDir, err := requirePath(getenv(EnvUpdateDir), devUpdateDir, deployment, EnvUpdateDir)
	if err != nil {
		reject("%v", err)
	}

	login := strings.TrimSpace(getenv(EnvAllowedLogin))
	if login == "" && !devNoAuth {
		reject("%s is required: the one Tailscale login allowed to write (or set %s=1 for local dev)", EnvAllowedLogin, EnvDevNoAuth)
	}
	if login != "" && !looksLikeLogin(login) {
		reject("%s %q is not a Tailscale login (expected name@domain)", EnvAllowedLogin, login)
	}
	if devNoAuth && deployment == DeploymentDocker {
		reject("%s must not be set when %s=%s: the potato is never unauthenticated", EnvDevNoAuth, EnvDeployment, DeploymentDocker)
	}

	hosts, err := parseHosts(getenv(EnvAllowedHosts), deployment)
	if err != nil {
		reject("%s: %v", EnvAllowedHosts, err)
	}

	budget := float64(defaultAIBudgetUSD)
	if raw := strings.TrimSpace(getenv(EnvAIBudgetUSD)); raw != "" {
		parsed, err := strconv.ParseFloat(raw, 64)
		// ParseFloat accepts NaN and Inf without complaint, and either would make
		// every /api/usage response unencodable (issue #52).
		if err != nil || parsed <= 0 || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			problems = append(problems, fmt.Errorf("%s must be a positive number, got %q", EnvAIBudgetUSD, raw))
		} else {
			budget = parsed
		}
	}

	similarity := defaultSimilarityThreshold
	if raw := strings.TrimSpace(getenv(EnvSimilarity)); raw != "" {
		parsed, err := strconv.ParseFloat(raw, 64)
		if err != nil || parsed <= 0 || parsed > 1 || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			problems = append(problems, fmt.Errorf("%s must be a number above 0 and at most 1, got %q", EnvSimilarity, raw))
		} else {
			similarity = parsed
		}
	}

	var transcriptLang []string
	if raw := strings.TrimSpace(getenv(EnvTranscriptLang)); raw != "" {
		langs, err := parseLangList(raw)
		if err != nil {
			reject("%s: %v", EnvTranscriptLang, err)
		} else {
			transcriptLang = langs
		}
	}

	glimmerURL := strings.TrimSpace(getenv(EnvGlimmerURL))
	glimmerToken := strings.TrimSpace(getenv(EnvGlimmerToken))
	if glimmerURL != "" {
		parsed, err := url.Parse(glimmerURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
			reject("%s must be an http or https address with no credentials in it, got %q", EnvGlimmerURL, glimmerURL)
		} else {
			glimmerURL = strings.TrimRight(parsed.String(), "/")
		}
		if glimmerToken == "" {
			reject("%s needs %s: Glimmer's consumer door requires a bearer token", EnvGlimmerURL, EnvGlimmerToken)
		}
	} else if glimmerToken != "" {
		reject("%s is set but %s is empty: there is no Glimmer to use the token on", EnvGlimmerToken, EnvGlimmerURL)
	}

	r2Host := strings.ToLower(strings.TrimSpace(getenv(EnvR2Host)))
	if r2Host != "" && !looksLikeHostname(r2Host) {
		reject("%s %q is not a hostname (host only, no scheme, port, path or wildcard)", EnvR2Host, r2Host)
	}

	diskWarnPct, err := parseInt(getenv(EnvDiskWarnPct), defaultDiskWarnPct, 1, 100)
	if err != nil {
		reject("%s: %v", EnvDiskWarnPct, err)
	}

	if len(problems) > 0 {
		return Config{}, errors.Join(problems...)
	}

	return Config{
		Deployment:          deployment,
		Port:                port,
		DataDir:             filepath.Clean(dataDir),
		UpdateDir:           filepath.Clean(updateDir),
		AllowedLogin:        login,
		AllowedHosts:        hosts,
		UID:                 uid,
		GID:                 gid,
		DevNoAuth:           devNoAuth,
		WorkerURL:           strings.TrimSpace(getenv(EnvWorkerURL)),
		WorkerToken:         strings.TrimSpace(getenv(EnvWorkerToken)),
		OpenRouterAPIKey:    strings.TrimSpace(getenv(EnvOpenRouterAPIKey)),
		TavilyAPIKey:        strings.TrimSpace(getenv(EnvTavilyAPIKey)),
		AIBudgetUSD:         budget,
		SimilarityThreshold: similarity,
		TranscriptLang:      transcriptLang,
		GlimmerURL:          glimmerURL,
		GlimmerToken:        glimmerToken,
		R2Host:              r2Host,
		DiskWarnPct:         diskWarnPct,
	}, nil
}

// parseLangList reads HARBOR_TRANSCRIPT_LANG: comma-separated language codes
// in preference order (en, en-US, de). A code is letters, digits and hyphens;
// anything else is refused at boot rather than passing as a track name.
func parseLangList(raw string) ([]string, error) {
	var langs []string
	for _, part := range strings.Split(raw, ",") {
		code := strings.ToLower(strings.TrimSpace(part))
		if code == "" {
			return nil, fmt.Errorf("empty language code in %q", raw)
		}
		for _, r := range code {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
				return nil, fmt.Errorf("%q is not a language code", code)
			}
		}
		langs = append(langs, code)
	}
	if len(langs) == 0 {
		return nil, fmt.Errorf("no language codes in %q", raw)
	}
	return langs, nil
}

// HealthURL is the loopback address `harbor healthcheck` probes. It reads
// HARBOR_PORT and nothing else: a copy of the server's environment is not the
// point, and a broken path must not make a healthy process look dead.
func HealthURL(getenv func(string) string) (string, error) {
	port, err := parseInt(getenv(EnvPort), defaultPort, 1, 65535)
	if err != nil {
		return "", fmt.Errorf("%s: %w", EnvPort, err)
	}
	return fmt.Sprintf("http://127.0.0.1:%d/healthz", port), nil
}

// parseDeployment accepts the two modes design.md §3 defines. An unset value is
// dev; a misspelled one is an error, never a silent fallback.
func parseDeployment(raw string) (Deployment, error) {
	switch Deployment(strings.ToLower(strings.TrimSpace(raw))) {
	case DeploymentDev:
		return DeploymentDev, nil
	case DeploymentDocker:
		return DeploymentDocker, nil
	case "":
		return DeploymentDev, nil
	default:
		return "", fmt.Errorf("%s: unknown deployment %q (want %q or %q)", EnvDeployment, raw, DeploymentDev, DeploymentDocker)
	}
}

// requirePath applies the dev default when the variable is unset, and requires
// an absolute path in docker, where "/" is read-only and a relative path would
// resolve somewhere unwritable.
func requirePath(raw, devDefault string, deployment Deployment, name string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		if deployment == DeploymentDocker {
			return "", fmt.Errorf("%s is required in %s mode", name, deployment)
		}
		value = devDefault
	}
	if deployment == DeploymentDocker && !filepath.IsAbs(value) {
		return "", fmt.Errorf("%s %q must be absolute in %s mode: the root filesystem is read-only", name, value, deployment)
	}
	return value, nil
}

// looksLikeLogin checks the shape of a Tailscale identity: a name, one @, and a
// domain. The value is compared exactly, so this only catches a pasted display
// name or a trailing space before it reaches the request path.
func looksLikeLogin(login string) bool {
	name, domain, found := strings.Cut(login, "@")
	return found && name != "" && domain != "" && !strings.ContainsAny(login, " \t/")
}

func parseInt(raw string, fallback, min, max int) (int, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return fallback, nil
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%q is not a number", raw)
	}
	if number < min || number > max {
		return 0, fmt.Errorf("%d is out of range [%d, %d]", number, min, max)
	}
	return number, nil
}

// parseBool accepts the spellings an operator actually types in .env. Anything
// else is an error: a typo must not silently disable an auth check.
func parseBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "0", "false", "no", "off":
		return false, nil
	case "1", "true", "yes", "on":
		return true, nil
	default:
		return false, fmt.Errorf("%q is not a boolean (want 0/1, true/false)", raw)
	}
}

// parseHosts lowercases and de-duplicates the Host allowlist, and rejects the
// shapes people paste by mistake (a URL, a path, a host:port pair). Ports are
// not part of the allowlist; the Host check compares hostnames only, because
// `tailscale serve` and the loopback publish use different ports for the same
// site (design.md §3).
func parseHosts(raw string, deployment Deployment) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if deployment == DeploymentDocker {
			return nil, fmt.Errorf("is required in %s mode: the tailnet hostname and localhost", DeploymentDocker)
		}
		trimmed = devAllowedHosts
	}

	seen := make(map[string]bool)
	hosts := make([]string, 0, 4)
	for _, entry := range strings.Split(trimmed, ",") {
		host := strings.ToLower(strings.TrimSpace(entry))
		if host == "" {
			continue
		}
		switch {
		case strings.Contains(host, "://"):
			return nil, fmt.Errorf("%q is a URL; list the hostname only", entry)
		case strings.ContainsAny(host, "/ \t"):
			return nil, fmt.Errorf("%q is not a hostname", entry)
		case strings.HasPrefix(host, "["):
			// [::1] is the one allowed bracketed form; [::1]:8897 is a mistake.
			if !strings.HasSuffix(host, "]") {
				return nil, fmt.Errorf("%q looks like host:port; list hostnames only", entry)
			}
		case strings.Count(host, ":") > 0:
			return nil, fmt.Errorf("%q looks like host:port; list hostnames only", entry)
		}
		if !seen[host] {
			seen[host] = true
			hosts = append(hosts, host)
		}
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("lists no hostnames")
	}

	// The container healthcheck probes http://127.0.0.1:<port>/healthz, and the
	// Host check runs on /healthz too. A docker config without 127.0.0.1 boots
	// fine and then answers 421 to every probe, so Docker marks a healthy image
	// unhealthy and the watcher rolls it back. Reject it at boot instead.
	if deployment == DeploymentDocker && !contains(hosts, "127.0.0.1") {
		return nil, fmt.Errorf("must include 127.0.0.1 in %s mode: the container healthcheck probes it, and a 421 there would fail a healthy image", DeploymentDocker)
	}
	return hosts, nil
}

// looksLikeHostname accepts one lowercase DNS name: labels of letters, digits
// and internal hyphens, at least one dot. No scheme, port, path, IPv6 literal
// or wildcard; the CSP interpolates it verbatim.
func looksLikeHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
