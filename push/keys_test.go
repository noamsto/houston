package push

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const vapidTestFileName = "vapid.json"

// newVAPIDFixture seeds dir with a generated pair and returns it.
func newVAPIDFixture(t *testing.T) (string, vapidKeys) {
	t.Helper()
	dir := t.TempDir()
	keys, err := loadVAPID(dir)
	if err != nil {
		t.Fatalf("loadVAPID on empty dir: %v", err)
	}
	return dir, keys
}

// writeVAPIDBody replaces <dir>/vapid.json with body and returns body.
func writeVAPIDBody(t *testing.T, dir, body string) []byte {
	t.Helper()
	path := filepath.Join(dir, vapidTestFileName)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("seed %s: %v", vapidTestFileName, err)
	}
	return []byte(body)
}

func readVAPIDBody(t *testing.T, dir string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, vapidTestFileName))
	if err != nil {
		t.Fatalf("read %s: %v", vapidTestFileName, err)
	}
	return b
}

func decodeVAPIDValue(t *testing.T, label, value string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		t.Fatalf("decode %s: %v", label, err)
	}
	return raw
}

func TestVAPIDCreatesKeyFile(t *testing.T) {
	dir := t.TempDir()
	keys, err := loadVAPID(dir)
	if err != nil {
		t.Fatalf("loadVAPID on empty dir: %v", err)
	}
	if keys.Public == "" || keys.Private == "" {
		t.Fatalf("loadVAPID returned an incomplete pair (public empty: %v, private empty: %v)", keys.Public == "", keys.Private == "")
	}

	// The public half must be an uncompressed P-256 point, the private half a
	// 32-byte scalar whose product is that point.
	public := decodeVAPIDValue(t, "public key", keys.Public)
	if len(public) != 65 {
		t.Fatalf("public key is %d bytes, want 65", len(public))
	}
	if public[0] != 0x04 {
		t.Fatalf("public key prefix is 0x%02x, want uncompressed 0x04", public[0])
	}
	point, err := ecdh.P256().NewPublicKey(public)
	if err != nil {
		t.Fatalf("public key is not a point on P-256: %v", err)
	}
	private := decodeVAPIDValue(t, "private key", keys.Private)
	if len(private) != 32 {
		t.Fatalf("private key is %d bytes, want 32", len(private))
	}
	scalar, err := ecdh.P256().NewPrivateKey(private)
	if err != nil {
		t.Fatalf("private key is not a P-256 scalar: %v", err)
	}
	if !bytes.Equal(scalar.PublicKey().Bytes(), point.Bytes()) {
		t.Fatal("public key does not belong to the private key")
	}

	// The file exists, holds exactly this pair, and is private to the owner.
	path := filepath.Join(dir, vapidTestFileName)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", vapidTestFileName, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("%s mode is %04o, want 0600", vapidTestFileName, got)
	}
	if info.Size() == 0 {
		t.Fatalf("%s is empty", vapidTestFileName)
	}
	var onDisk map[string]string
	body := readVAPIDBody(t, dir)
	if err := json.Unmarshal(body, &onDisk); err != nil {
		t.Fatalf("%s is not a JSON object: %v", vapidTestFileName, err)
	}
	if onDisk["public"] != keys.Public {
		t.Fatalf("%s public field does not match the returned key", vapidTestFileName)
	}
	if onDisk["private"] != keys.Private {
		t.Fatalf("%s private field does not match the returned key", vapidTestFileName)
	}
}

func TestVAPIDSecondLoadIsStable(t *testing.T) {
	dir, first := newVAPIDFixture(t)
	before := readVAPIDBody(t, dir)

	second, err := loadVAPID(dir)
	if err != nil {
		t.Fatalf("second loadVAPID: %v", err)
	}
	if second != first {
		t.Fatal("second loadVAPID returned a different pair")
	}
	if after := readVAPIDBody(t, dir); string(after) != string(before) {
		t.Fatalf("%s was rewritten by a load", vapidTestFileName)
	}

	// A third load in a fresh process-like step still returns the same bytes.
	third, err := loadVAPID(dir)
	if err != nil {
		t.Fatalf("third loadVAPID: %v", err)
	}
	if third != first {
		t.Fatal("third loadVAPID returned a different pair")
	}
}

func TestVAPIDMissingDirIsCreated(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "houston", "status")
	if _, err := loadVAPID(dir); err != nil {
		t.Fatalf("loadVAPID on a missing dir: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat status dir: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("%s is not a directory", dir)
	}
	if perm := info.Mode().Perm(); perm&0o022 != 0 {
		t.Fatalf("status dir mode is %04o, want no group/other write", perm)
	}
	if _, err := os.Stat(filepath.Join(dir, vapidTestFileName)); err != nil {
		t.Fatalf("stat %s: %v", vapidTestFileName, err)
	}
}

func TestVAPIDCorruptFileErrors(t *testing.T) {
	_, valid := newVAPIDFixture(t)

	validPair := `{"public":"` + valid.Public + `","private":"` + valid.Private + `"}`
	shortPublic := base64.RawURLEncoding.EncodeToString(make([]byte, 64))
	offCurve := make([]byte, 65)
	offCurve[0] = 0x04
	for i := 1; i < len(offCurve); i++ {
		offCurve[i] = 0xAA
	}
	offCurvePublic := base64.RawURLEncoding.EncodeToString(offCurve)
	shortPrivate := base64.RawURLEncoding.EncodeToString(make([]byte, 16))

	cases := []struct {
		name string
		body string
	}{
		{"not json", "nothing to see here\n"},
		{"truncated pair", validPair[:len(validPair)-1]},
		{"empty object", `{}`},
		{"wrong types", `{"public":1,"private":2}`},
		{"public missing", `{"private":"` + valid.Private + `"}`},
		{"private missing", `{"public":"` + valid.Public + `"}`},
		{"public not a point length", `{"public":"` + shortPublic + `","private":"` + valid.Private + `"}`},
		{"public not on the curve", `{"public":"` + offCurvePublic + `","private":"` + valid.Private + `"}`},
		{"public not base64url", `{"public":"***","private":"` + valid.Private + `"}`},
		{"private too short", `{"public":"` + valid.Public + `","private":"` + shortPrivate + `"}`},
		{"private not base64url", `{"public":"` + valid.Public + `","private":"***"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			before := writeVAPIDBody(t, dir, tc.body)

			_, err := loadVAPID(dir)
			if err == nil {
				t.Fatal("loadVAPID accepted a corrupt key file")
			}
			if strings.Contains(err.Error(), valid.Private) {
				t.Fatal("loadVAPID error leaks the private key")
			}
			if after := readVAPIDBody(t, dir); string(after) != string(before) {
				t.Fatal("loadVAPID rewrote a corrupt key file")
			}
			if extra := vapidDirEntries(t, dir); len(extra) != 1 || extra[0] != vapidTestFileName {
				t.Fatalf("corrupt load left files behind: %v", extra)
			}
		})
	}
}

func TestVAPIDEmptyFileErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"zero bytes", ""},
		{"whitespace", " \n\t "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			before := writeVAPIDBody(t, dir, tc.body)

			_, err := loadVAPID(dir)
			if err == nil {
				t.Fatal("loadVAPID accepted an empty key file")
			}
			if after := readVAPIDBody(t, dir); string(after) != string(before) {
				t.Fatal("loadVAPID rewrote an empty key file")
			}
		})
	}
}

func TestVAPIDErrorNeverCarriesThePrivateKey(t *testing.T) {
	dir, valid := newVAPIDFixture(t)
	// A pair whose public half is unusable: the error must name the problem,
	// never the material.
	writeVAPIDBody(t, dir, `{"public":"AAAA","private":"`+valid.Private+`"}`)

	_, err := loadVAPID(dir)
	if err == nil {
		t.Fatal("loadVAPID accepted a wrong-shaped pair")
	}
	if strings.Contains(err.Error(), valid.Private) {
		t.Fatal("loadVAPID error leaks the private key")
	}
	// The raw scalar must not surface either: a hex or base64 rendering of it
	// would be just as usable as the stored field.
	raw := decodeVAPIDValue(t, "private key", valid.Private)
	for _, rendering := range []string{
		base64.RawURLEncoding.EncodeToString(raw),
		base64.URLEncoding.EncodeToString(raw),
		hex.EncodeToString(raw),
	} {
		if strings.Contains(err.Error(), rendering) {
			t.Fatal("loadVAPID error leaks the private key")
		}
	}
}

func TestVAPIDLoadedPairIsReturnedUnchanged(t *testing.T) {
	dir := t.TempDir()
	// A hand-placed, coherent pair written by the owner is honoured as-is.
	seeded, err := loadVAPID(dir)
	if err != nil {
		t.Fatalf("seed pair: %v", err)
	}
	path := filepath.Join(dir, vapidTestFileName)
	body := `{"public":"` + seeded.Public + `","private":"` + seeded.Private + `"}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("rewrite %s: %v", vapidTestFileName, err)
	}

	loaded, err := loadVAPID(dir)
	if err != nil {
		t.Fatalf("loadVAPID: %v", err)
	}
	if loaded != seeded {
		t.Fatal("loadVAPID changed a valid pair")
	}
	if after := readVAPIDBody(t, dir); string(after) != body {
		t.Fatalf("loadVAPID rewrote a valid %s", vapidTestFileName)
	}
}

// TestVAPIDRegeneratedOverLiveSubscriptionsWarns is the silent-outage case: a
// vapid.json that vanished while push-subscriptions.json still lists devices
// leaves every one of them subscribed with a key houston no longer signs with,
// so each later push is refused and the phone goes quiet. houston still starts
// (a missing file is not a corrupt one), but it says so once, without an
// endpoint or a key.
func TestVAPIDRegeneratedOverLiveSubscriptionsWarns(t *testing.T) {
	dir := t.TempDir()
	if _, err := loadVAPID(dir); err != nil {
		t.Fatalf("loadVAPID on empty dir: %v", err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	sub := subAt(t, "one")
	if _, err := st.Add(sub, nil); err != nil {
		t.Fatalf("Add: %v", err)
	}
	// The key file is lost; the subscriptions are not.
	if err := os.Remove(filepath.Join(dir, vapidTestFileName)); err != nil {
		t.Fatalf("remove %s: %v", vapidTestFileName, err)
	}

	logs := captureSlog(t)
	keys, err := loadVAPID(dir)
	if err != nil {
		t.Fatalf("loadVAPID with live subscriptions and no key file: %v", err)
	}
	if keys.Public == "" || keys.Private == "" {
		t.Fatal("loadVAPID returned an unusable pair instead of regenerating")
	}
	// The pair a browser will be handed must be a coherent one, not two strings.
	if _, err := parseVAPID(readVAPIDBody(t, dir)); err != nil {
		t.Fatalf("the regenerated pair does not parse: %v", err)
	}

	logged := logs.String()
	if !strings.Contains(logged, vapidTestFileName) {
		t.Fatalf("regenerating over live subscriptions logged nothing about it: %q", logged)
	}
	if !strings.Contains(logged, "WARN") {
		t.Fatalf("the stale-key line is not a warning: %q", logged)
	}
	if strings.Contains(logged, keys.Private) || strings.Contains(logged, keys.Public) {
		t.Fatalf("the warning carries a key: %q", logged)
	}
	if strings.Contains(logged, sub.Endpoint) || strings.Contains(logged, "push.apple.com") {
		t.Fatalf("the warning carries an endpoint: %q", logged)
	}
}

// TestVAPIDFirstStartLogsNothing keeps the warning honest: a first start has no
// stored subscription to bind to a lost key.
func TestVAPIDFirstStartLogsNothing(t *testing.T) {
	logs := captureSlog(t)
	if _, err := loadVAPID(t.TempDir()); err != nil {
		t.Fatalf("loadVAPID on empty dir: %v", err)
	}
	if got := logs.String(); got != "" {
		t.Fatalf("a first start logged %q, want nothing", got)
	}
}

func vapidDirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}
