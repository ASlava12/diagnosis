// Package config loads service configuration from environment and files.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config contains runtime configuration for the diagnostic MCP server.
type Config struct {
	Mode                               string
	Warning, Critical, PressureWarning int64
	History                            bool
	Addr                               string        `json:"addr"`
	Path                               string        `json:"path"`
	Transport                          string        `json:"transport"`
	SSEPath                            string        `json:"sse_path"`
	Stateless                          bool          `json:"stateless"`
	AllowedHosts                       []string      `json:"allowed_hosts"`
	DisableLocalhostProtect            bool          `json:"disable_localhost_protection"`
	MaxRequestBodyBytes                int64         `json:"max_request_body_bytes"`
	MaxConcurrentRequests              int           `json:"max_concurrent_requests"`
	MaxConcurrentStreams               int           `json:"max_concurrent_streams"`
	RequestTimeout                     time.Duration `json:"request_timeout"`
	SessionTimeout                     time.Duration `json:"session_timeout"`
	MaxOutputBytes                     int64         `json:"max_output_bytes"`
	MaxSteps                           int           `json:"max_steps"`
	MaxIterations                      int           `json:"max_iterations"`
	MaxProcessScan                     int           `json:"max_process_scan"`
	MaxCPUSample                       int           `json:"max_cpu_sample"`
	MaxResultItems                     int           `json:"max_result_items"`
	MaxJSONDepth                       int           `json:"max_json_depth"`
	TLSCertFile                        string        `json:"tls_cert_file"`
	TLSKeyFile                         string        `json:"tls_key_file"`
	TLSClientCAFile                    string        `json:"tls_client_ca_file"`
	TLSMinVersion                      string        `json:"tls_min_version"`
	Keys                               []string      `json:"-"`
}

// Load reads environment, including optional key file.
func Load() (*Config, error) {
	for _, key := range []string{"DIAG_HISTORY", "DIAG_STATELESS", "DIAG_DISABLE_LOCALHOST_PROTECTION"} {
		if v := envStr(key, ""); v != "" {
			if _, err := strconv.ParseBool(strings.ToLower(v)); err != nil {
				return nil, fmt.Errorf("invalid boolean for %s", key)
			}
		}
	}
	cfg := &Config{
		Warning: envInt64("DIAG_WARN_PERCENT", 90), Critical: envInt64("DIAG_CRITICAL_PERCENT", 97), PressureWarning: envInt64("DIAG_PSI_WARN_PERCENT", 20),
		Mode: strings.ToLower(envStr("DIAG_MODE", "full")), History: envBool("DIAG_HISTORY", true),
		Addr:                    envStr("DIAG_ADDR", "127.0.0.1:8080"),
		Path:                    envStr("DIAG_MCP_PATH", "/mcp"),
		Transport:               envStr("DIAG_TRANSPORT", "streamable"),
		SSEPath:                 envStr("DIAG_SSE_PATH", "/sse"),
		Stateless:               envBool("DIAG_STATELESS", false),
		AllowedHosts:            envList("DIAG_ALLOWED_HOSTS"),
		DisableLocalhostProtect: envBool("DIAG_DISABLE_LOCALHOST_PROTECTION", false),
		MaxRequestBodyBytes:     envInt64("DIAG_MAX_REQUEST_BODY_BYTES", 256<<10),
		MaxConcurrentRequests:   int(envInt64("DIAG_MAX_CONCURRENT_REQUESTS", 8)),
		MaxConcurrentStreams:    int(envInt64("DIAG_MAX_CONCURRENT_STREAMS", 8)),
		RequestTimeout:          envDuration("DIAG_REQUEST_TIMEOUT", 30*time.Second),
		SessionTimeout:          envDuration("DIAG_SESSION_TIMEOUT", 5*time.Minute),
		MaxOutputBytes:          envInt64("DIAG_MAX_OUTPUT_BYTES", 2<<20),
		MaxSteps:                int(envInt64("DIAG_MAX_STEPS", 20)),
		MaxIterations:           int(envInt64("DIAG_MAX_ITERATIONS", 200)),
		MaxProcessScan:          int(envInt64("DIAG_MAX_PROCESS_SCAN", 5000)),
		MaxCPUSample:            int(envInt64("DIAG_MAX_CPU_SAMPLE", 200)),
		MaxResultItems:          int(envInt64("DIAG_MAX_RESULT_ITEMS", 200)),
		MaxJSONDepth:            int(envInt64("DIAG_MAX_JSON_DEPTH", 10)),
		TLSCertFile:             envStr("DIAG_TLS_CERT_FILE", ""),
		TLSKeyFile:              envStr("DIAG_TLS_KEY_FILE", ""),
		TLSClientCAFile:         envStr("DIAG_TLS_CLIENT_CA_FILE", ""),
		TLSMinVersion:           envStr("DIAG_TLS_MIN_VERSION", "1.2"),
	}
	if _, port, e := net.SplitHostPort(cfg.Addr); e != nil || port == "" {
		return nil, fmt.Errorf("invalid DIAG_ADDR")
	} else if n, e := strconv.ParseUint(port, 10, 16); e != nil || n == 0 {
		return nil, fmt.Errorf("invalid TCP port")
	}
	for _, p := range []string{cfg.Path, cfg.SSEPath} {
		if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, " {}?#\t\n%") || filepath.Clean(p) != p || p == "/healthz" || p == "/readyz" {
			return nil, fmt.Errorf("invalid MCP or SSE endpoint")
		}
	}
	if strings.EqualFold(cfg.Transport, "both") && cfg.Path == cfg.SSEPath {
		return nil, fmt.Errorf("duplicate endpoints")
	}
	switch os.Getenv("DIAG_LANDLOCK") {
	case "", "off", "required":
	default:
		return nil, fmt.Errorf("invalid DIAG_LANDLOCK")
	}
	switch os.Getenv("DIAG_SANDBOX") {
	case "", "tsync", "legacy":
	default:
		return nil, fmt.Errorf("invalid DIAG_SANDBOX")
	}
	if cfg.Warning < 1 || cfg.Critical <= cfg.Warning || cfg.Critical > 100 || cfg.PressureWarning < 1 || cfg.PressureWarning > 100 {
		return nil, fmt.Errorf("invalid diagnostic thresholds")
	}
	if cfg.Mode != "full" && cfg.Mode != "compact" {
		return nil, fmt.Errorf("DIAG_MODE must be full or compact")
	}
	if cfg.MaxProcessScan <= 0 || cfg.MaxCPUSample <= 0 || cfg.SessionTimeout < 0 || cfg.MaxOutputBytes <= 0 || cfg.MaxRequestBodyBytes <= 0 || cfg.MaxConcurrentRequests <= 0 || cfg.MaxConcurrentStreams <= 0 || cfg.RequestTimeout <= 0 || cfg.MaxSteps <= 0 || cfg.MaxIterations <= 0 || cfg.MaxResultItems <= 0 || cfg.MaxJSONDepth <= 0 {
		return nil, fmt.Errorf("diagnostic limits must be positive")
	}
	cfg.Transport = strings.ToLower(cfg.Transport)
	switch cfg.Transport {
	case "streamable", "sse", "both":
	default:
		return nil, fmt.Errorf("DIAG_TRANSPORT must be streamable, sse or both")
	}
	if cfg.Path == "" {
		return nil, fmt.Errorf("DIAG_MCP_PATH is empty")
	}
	if cfg.SSEPath == "" {
		return nil, fmt.Errorf("DIAG_SSE_PATH is empty")
	}
	if (cfg.TLSCertFile == "") != (cfg.TLSKeyFile == "") {
		return nil, fmt.Errorf("DIAG_TLS_CERT_FILE and DIAG_TLS_KEY_FILE must both be set or both empty")
	}
	if cfg.TLSClientCAFile != "" && !cfg.TLSEnabled() {
		return nil, fmt.Errorf("DIAG_TLS_CLIENT_CA_FILE (mTLS) requires DIAG_TLS_CERT_FILE and DIAG_TLS_KEY_FILE")
	}
	switch cfg.TLSMinVersion {
	case "1.2", "1.3":
	default:
		return nil, fmt.Errorf("DIAG_TLS_MIN_VERSION must be 1.2 or 1.3")
	}
	keys, err := loadKeys()
	if err != nil {
		return nil, err
	}
	cfg.Keys = keys
	if len(cfg.Keys) == 0 {
		return nil, fmt.Errorf("no API keys configured: set DIAGNOSTIC_API_KEYS or DIAGNOSTIC_API_KEYS_FILE")
	}
	return cfg, nil
}

func loadKeys() ([]string, error) {
	var keys []string
	if envKeys := envStr("DIAGNOSTIC_API_KEYS", ""); envKeys != "" {
		keys = append(keys, splitTrim(envKeys, ",\n")...)
	}
	files := envList("DIAGNOSTIC_API_KEYS_FILE")
	for _, file := range files {
		fileKeys, err := loadKeyFile(file)
		if err != nil {
			return nil, fmt.Errorf("cannot read or parse configured key file")
		}
		keys = append(keys, fileKeys...)
	}
	return dedup(keys), nil
}

func loadKeyFile(path string) ([]string, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if len(data) > 64<<10 {
		return nil, fmt.Errorf("key file exceeds 64 KiB")
	}
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return parseKeyJSON(data)
	default:
		var out []string
		for _, line := range splitTrim(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			out = append(out, line)
		}
		return out, nil
	}
}

type jsonKeys struct {
	Keys []struct {
		ID           string `json:"id"`
		Key          string `json:"key"`
		SHA256       string `json:"sha256"`
		KeySHA256Hex string `json:"key_sha256_hex"`
		Disabled     bool   `json:"disabled"`
	} `json:"keys"`
	APIKeys []string          `json:"api_keys"`
	KeysMap map[string]string `json:"keys_map"`
}

func parseKeyJSON(data []byte) ([]string, error) {
	var j jsonKeys
	if err := json.Unmarshal(data, &j); err != nil {
		var array []string
		if err2 := json.Unmarshal(data, &array); err2 == nil {
			return dedup(array), nil
		}
		return nil, err
	}
	var out []string
	for _, k := range j.Keys {
		if k.Disabled {
			continue
		}
		hash := firstNonEmpty(k.SHA256, k.KeySHA256Hex)
		if hash != "" {
			normalized := normalizeHash(hash)
			if normalized == "" {
				return nil, fmt.Errorf("invalid key hash")
			}
			out = append(out, normalized)
			continue
		}
		if k.Key != "" {
			out = append(out, k.Key)
			continue
		}
		if k.ID != "" {
			return nil, fmt.Errorf("key identifier requires a credential")
		}
	}
	out = append(out, j.APIKeys...)
	for _, v := range j.KeysMap {
		out = append(out, v)
	}
	return dedup(out), nil
}

func normalizeHash(h string) string {
	h = strings.TrimSpace(h)
	h = strings.ToLower(h)
	if strings.HasPrefix(h, "sha256:") {
		return h
	}
	if _, err := hex.DecodeString(h); err == nil && len(h) == 2*sha256.Size {
		return "sha256:" + h
	}
	return ""
}

func envStr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func envList(key string) []string {
	v := os.Getenv(key)
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return dedup(splitTrim(v, ",\n"))
}

func envBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func envInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return -1
	}
	return n
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return -1
	}
	return d
}

func splitTrim(s, seps string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return strings.ContainsRune(seps, r)
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func dedup(in []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// TLSEnabled reports whether HTTPS with a server certificate is configured.
func (c *Config) TLSEnabled() bool {
	return c != nil && c.TLSCertFile != "" && c.TLSKeyFile != ""
}

// MTLSRequired reports whether client certificates must be presented and verified.
func (c *Config) MTLSRequired() bool {
	return c.TLSEnabled() && c.TLSClientCAFile != ""
}
