package execenv

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// CodexIdentityFingerprint records which protected developer text a Codex
// thread was started with. Codex persists developerInstructions at
// thread/start and ignores updates on resume, so the daemon gates resume on
// this fingerprint and starts a fresh thread on mismatch.
type CodexIdentityFingerprint struct {
	Schema         int    `json:"schema"`
	SessionID      string `json:"session_id"`
	IdentitySHA256 string `json:"identity_sha256"`
	DeliveryMode   string `json:"delivery_mode"` // "developer" | "file"
}

const codexIdentityFingerprintSchema = 1

// CodexIdentityFingerprintPath returns the per-conversation fingerprint path,
// or "" when there is no stable agent/issue key.
func CodexIdentityFingerprintPath(profile string, task TaskContextForEnv) string {
	store := CodexSessionStorePath(profile, task)
	if store == "" {
		return ""
	}
	return filepath.Join(store, "codex-identity.json")
}

// CodexIdentityHash returns the hex SHA-256 of the developer text.
func CodexIdentityHash(developerText string) string {
	sum := sha256.Sum256([]byte(developerText))
	return hex.EncodeToString(sum[:])
}

// ReadCodexIdentityFingerprint reads the stored fingerprint. A missing file is
// returned as os.ErrNotExist so callers can distinguish "never written" from
// an I/O failure; both fail closed and start a fresh thread.
func ReadCodexIdentityFingerprint(profile string, task TaskContextForEnv) (CodexIdentityFingerprint, error) {
	path := CodexIdentityFingerprintPath(profile, task)
	if path == "" {
		return CodexIdentityFingerprint{}, fmt.Errorf("codex identity fingerprint: no profile path")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return CodexIdentityFingerprint{}, err
	}
	var fp CodexIdentityFingerprint
	if err := json.Unmarshal(data, &fp); err != nil {
		return CodexIdentityFingerprint{}, fmt.Errorf("decode codex identity fingerprint %s: %w", path, err)
	}
	return fp, nil
}

// WriteCodexIdentityFingerprint atomically replaces the fingerprint. The file
// is 0600 because it names a session and a content hash, not because it holds
// secrets.
func WriteCodexIdentityFingerprint(profile string, task TaskContextForEnv, fp CodexIdentityFingerprint) error {
	path := CodexIdentityFingerprintPath(profile, task)
	if path == "" {
		return fmt.Errorf("codex identity fingerprint: no profile path")
	}
	if fp.Schema == 0 {
		fp.Schema = codexIdentityFingerprintSchema
	}
	data, err := json.Marshal(fp)
	if err != nil {
		return fmt.Errorf("encode codex identity fingerprint: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create codex identity fingerprint dir: %w", err)
	}
	return writeFileAtomic(path, data, 0o600)
}
