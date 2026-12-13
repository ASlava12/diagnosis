package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadFromEnvAndHashedKeyFile(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "keys.json")
	if err := os.WriteFile(keyFile, []byte(`{"keys":[{"id":"ci","key_sha256_hex":"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad","disabled":false},{"id":"off","key":"nope","disabled":true}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIAGNOSTIC_API_KEYS", "")
	t.Setenv("DIAGNOSTIC_API_KEYS_FILE", keyFile)
	t.Setenv("DIAG_ADDR", ":9999")
	t.Setenv("DIAG_TRANSPORT", "both")
	t.Setenv("DIAG_ALLOWED_HOSTS", "diag.example")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":9999" || cfg.Transport != "both" || len(cfg.AllowedHosts) != 1 {
		t.Fatalf("unexpected cfg %+v", cfg)
	}
	if len(cfg.Keys) != 1 || cfg.Keys[0] != "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("unexpected keys: %#v", cfg.Keys)
	}
}

func TestLoadValidatesTLSConfig(t *testing.T) {
	base := func(t *testing.T) {
		t.Setenv("DIAGNOSTIC_API_KEYS", "k1")
		for _, k := range []string{"DIAG_TLS_CERT_FILE", "DIAG_TLS_KEY_FILE", "DIAG_TLS_CLIENT_CA_FILE", "DIAG_TLS_MIN_VERSION"} {
			t.Setenv(k, "")
		}
	}

	t.Run("cert without key is rejected", func(t *testing.T) {
		base(t)
		t.Setenv("DIAG_TLS_CERT_FILE", "/x/cert.pem")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for cert without key")
		}
	})

	t.Run("client CA without server cert is rejected", func(t *testing.T) {
		base(t)
		t.Setenv("DIAG_TLS_CLIENT_CA_FILE", "/x/ca.pem")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for client CA without server cert")
		}
	})

	t.Run("bad min version is rejected", func(t *testing.T) {
		base(t)
		t.Setenv("DIAG_TLS_CERT_FILE", "/x/cert.pem")
		t.Setenv("DIAG_TLS_KEY_FILE", "/x/key.pem")
		t.Setenv("DIAG_TLS_MIN_VERSION", "0.9")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for bad TLS min version")
		}
	})

	t.Run("valid mTLS config is accepted and derived flags are set", func(t *testing.T) {
		base(t)
		t.Setenv("DIAG_TLS_CERT_FILE", "/x/cert.pem")
		t.Setenv("DIAG_TLS_KEY_FILE", "/x/key.pem")
		t.Setenv("DIAG_TLS_CLIENT_CA_FILE", "/x/ca.pem")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !cfg.TLSEnabled() {
			t.Fatal("expected TLSEnabled true")
		}
		if !cfg.MTLSRequired() {
			t.Fatal("expected MTLSRequired true")
		}
	})
}

func TestInvalidRuntimeSettings(t *testing.T) {
	t.Setenv("DIAGNOSTIC_API_KEYS", "fixture")
	t.Setenv("DIAGNOSTIC_API_KEYS_FILE", "")
	for key, value := range map[string]string{
		"DIAG_ADDR": "127.0.0.1:99999", "DIAG_LANDLOCK": "maybe", "DIAG_MAX_STEPS": "huge",
		"DIAG_REQUEST_TIMEOUT": "oops", "DIAG_MCP_PATH": "/readyz", "DIAG_HISTORY": "probably",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, err := Load(); err == nil {
				t.Error("accepted malformed configuration")
			}
		})
	}
	for _, raw := range []string{`{"keys":[{"id":"public"}]}`, `{"keys":[{"sha256":"plaintext"}]}`} {
		if _, err := parseKeyJSON([]byte(raw)); err == nil {
			t.Error("accepted invalid key")
		}
	}
}
