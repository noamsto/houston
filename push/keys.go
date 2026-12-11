package push

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	webpush "github.com/SherClockHolmes/webpush-go"
)

// vapidKeys is the VAPID pair: the public half is handed to browsers in the
// applicationServerKey of pushManager.subscribe, the private half signs the
// VAPID JWT of every push. The private half never leaves this file: it is not
// served, not logged, and never quoted in an error.
type vapidKeys struct {
	Public  string `json:"public"`
	Private string `json:"private"`
}

const (
	vapidFileName = "vapid.json"
	// vapidFileMode is the only mode the key file is ever created with: no
	// window exists in which the private key is readable by anyone else,
	// because the temp file is chmod-ed before the first byte is written.
	vapidFileMode = 0o600
	vapidDirMode  = 0o755
	// A VAPID public key is the uncompressed SEC1 encoding of a P-256 point
	// (0x04 ‖ X ‖ Y), the private key a 32-byte scalar.
	vapidPublicBytes  = 65
	vapidPrivateBytes = 32
)

// loadVAPID returns the VAPID pair stored under dir, generating and storing one
// on first use.
//
// A key file that cannot be read or does not hold a usable pair is an error,
// never a reason to regenerate: every subscription the browsers already hold is
// bound to this key, so silently replacing it would turn every stored
// subscription into a push that the push service rejects. The caller decides
// what a broken key file means (server.New refuses to start).
func loadVAPID(dir string) (vapidKeys, error) {
	path := filepath.Join(dir, vapidFileName)
	body, err := os.ReadFile(path) //nolint:gosec // VAPID key file in houston's own state dir
	switch {
	case err == nil:
		return parseVAPID(body)
	case errors.Is(err, fs.ErrNotExist):
		return createVAPID(dir, path)
	default:
		return vapidKeys{}, fmt.Errorf("push: read %s: %w", vapidFileName, err)
	}
}

// parseVAPID checks a key file's contents. It is deliberately strict: the pair
// must be complete, both halves must be base64url, the public half must be a
// 65-byte uncompressed P-256 point, and that point must be the one the private
// half produces. Errors name the field that failed and never carry the value.
func parseVAPID(body []byte) (vapidKeys, error) {
	var keys vapidKeys
	if err := json.Unmarshal(body, &keys); err != nil {
		// json's own text names at most the offending byte, not the document.
		return vapidKeys{}, fmt.Errorf("push: %s is not valid JSON: %w", vapidFileName, err)
	}
	if keys.Public == "" {
		return vapidKeys{}, fmt.Errorf("push: %s has no public key", vapidFileName)
	}
	if keys.Private == "" {
		return vapidKeys{}, fmt.Errorf("push: %s has no private key", vapidFileName)
	}
	public, err := base64.RawURLEncoding.DecodeString(keys.Public)
	if err != nil {
		return vapidKeys{}, fmt.Errorf("push: %s public key is not base64url", vapidFileName)
	}
	if len(public) != vapidPublicBytes || public[0] != 0x04 {
		return vapidKeys{}, fmt.Errorf("push: %s public key is not a %d-byte uncompressed P-256 point", vapidFileName, vapidPublicBytes)
	}
	curve := ecdh.P256()
	if _, err := curve.NewPublicKey(public); err != nil {
		return vapidKeys{}, fmt.Errorf("push: %s public key is not a point on P-256", vapidFileName)
	}
	private, err := base64.RawURLEncoding.DecodeString(keys.Private)
	if err != nil {
		return vapidKeys{}, fmt.Errorf("push: %s private key is not base64url", vapidFileName)
	}
	if len(private) != vapidPrivateBytes {
		return vapidKeys{}, fmt.Errorf("push: %s private key is %d bytes, want %d", vapidFileName, len(private), vapidPrivateBytes)
	}
	scalar, err := curve.NewPrivateKey(private)
	if err != nil {
		return vapidKeys{}, fmt.Errorf("push: %s private key is not a P-256 scalar", vapidFileName)
	}
	if !bytes.Equal(scalar.PublicKey().Bytes(), public) {
		return vapidKeys{}, fmt.Errorf("push: %s public key does not belong to its private key", vapidFileName)
	}
	return keys, nil
}

// createVAPID mints a pair and stores it, then returns it.
func createVAPID(dir, path string) (vapidKeys, error) {
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return vapidKeys{}, fmt.Errorf("push: generate vapid keys: %w", err)
	}
	keys := vapidKeys{Public: public, Private: private}
	body, err := marshalVAPID(keys)
	if err != nil {
		return vapidKeys{}, err
	}
	// The same gate a loaded pair must pass, so a generator regression cannot
	// leave an unusable file behind.
	if _, err := parseVAPID(body); err != nil {
		return vapidKeys{}, fmt.Errorf("push: generated vapid keys are unusable: %w", err)
	}
	if err := writeVAPID(dir, path, keys); err != nil {
		return vapidKeys{}, err
	}
	return keys, nil
}

// writeVAPID stores keys at path atomically: a temp file in the same directory,
// mode 0600 before the key bytes are written, renamed into place. A reader
// either sees no file or the complete pair, and a crash mid-write cannot leave
// a half-written key file at the final name. There is no fsync: a lost key file
// after a power cut is regenerated, which is the same outcome as a first start.
func writeVAPID(dir, path string, keys vapidKeys) error {
	body, err := marshalVAPID(keys)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, vapidDirMode); err != nil {
		return fmt.Errorf("push: create status dir: %w", err)
	}
	f, err := os.CreateTemp(dir, vapidFileName+".tmp-*")
	if err != nil {
		return fmt.Errorf("push: create %s: %w", vapidFileName, err)
	}
	tmp := f.Name()
	// CreateTemp makes the file 0600 before umask, but chmod explicitly so the
	// mode holds whatever the umask does, and do it before any key byte lands.
	if err := f.Chmod(vapidFileMode); err != nil {
		discardVAPIDTemp(f, tmp)
		return fmt.Errorf("push: set %s mode: %w", vapidFileName, err)
	}
	if _, err := f.Write(body); err != nil {
		discardVAPIDTemp(f, tmp)
		return fmt.Errorf("push: write %s: %w", vapidFileName, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("push: write %s: %w", vapidFileName, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("push: store %s: %w", vapidFileName, err)
	}
	return nil
}

// discardVAPIDTemp drops a failed temp file; its bytes, if any, were written by
// this package only.
func discardVAPIDTemp(f *os.File, tmp string) {
	_ = f.Close()
	_ = os.Remove(tmp)
}

// marshalVAPID encodes a pair for the key file.
func marshalVAPID(keys vapidKeys) ([]byte, error) {
	body, err := json.Marshal(keys)
	if err != nil {
		// Unreachable for two strings, but the failure must stay a failure.
		return nil, fmt.Errorf("push: encode %s: %w", vapidFileName, err)
	}
	return append(body, '\n'), nil
}
