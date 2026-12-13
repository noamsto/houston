package chat

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var updateGoldens = flag.Bool("update", false, "rewrite golden files")

// goldenFixtures lists the fixtures with a matching *.golden.jsonl file,
// checked by TestClaudeGolden. subagent_task.jsonl is deliberately excluded:
// its expected output depends on whether the subagent file exists, which
// TestClaudeSubagentLink exercises directly instead of via a golden file.
var goldenFixtures = []string{
	"human",
	"human_image",
	"task_notification",
	"compact_summary",
	"is_meta",
	"sidechain",
	"split_message",
	"parallel_tools",
	"queued_prompt",
	"legacy_no_origin",
	"unknown_origin",
	"queue_operation",
	"noise",
	"system_reminder",
	"task_notification_legacy",
}

func fixturePath(name string) string {
	return filepath.Join("testdata", "claude", name+".jsonl")
}

func goldenPath(name string) string {
	return filepath.Join("testdata", "claude", name+".golden.jsonl")
}

// marshalUpdates renders updates the same way a golden file is stored: one
// compact JSON object per line, in order.
func marshalUpdates(t *testing.T, updates []Update) []byte {
	t.Helper()
	var buf bytes.Buffer
	for _, u := range updates {
		b, err := json.Marshal(u)
		if err != nil {
			t.Fatalf("marshal update: %v", err)
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func copyToTemp(t *testing.T, dir, sid string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, sid+".jsonl")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write fixture copy: %v", err)
	}
	return path
}

func TestClaudeGolden(t *testing.T) {
	for _, name := range goldenFixtures {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(fixturePath(name))
			if err != nil {
				t.Fatalf("read fixture: %v", err)
			}

			dir := t.TempDir()
			path := copyToTemp(t, dir, "s1", raw)

			r := NewClaude(nil)
			got, _, reset, err := r.Read(path, Cursor{})
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if reset {
				t.Fatalf("Read reported reset on a fresh file")
			}

			gp := goldenPath(name)
			gotBytes := marshalUpdates(t, got)

			if *updateGoldens {
				if err := os.WriteFile(gp, gotBytes, 0o644); err != nil {
					t.Fatalf("write golden: %v", err)
				}
				return
			}

			want, err := os.ReadFile(gp)
			if err != nil {
				t.Fatalf("read golden (run with -update to create it): %v", err)
			}
			if !bytes.Equal(gotBytes, want) {
				t.Fatalf("golden mismatch for %s:\n got: %s\nwant: %s", name, gotBytes, want)
			}
		})
	}
}

// TestClaudeSubagentLink: _meta.subagent appears on the Agent
// tool's tool_call_update only when the subagent file it names actually
// exists next to the transcript.
func TestClaudeSubagentLink(t *testing.T) {
	raw, err := os.ReadFile(fixturePath("subagent_task"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	r := NewClaude(nil)

	t.Run("without subagent file", func(t *testing.T) {
		dir := t.TempDir()
		path := copyToTemp(t, dir, "s1", raw)
		updates, _, _, err := r.Read(path, Cursor{})
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		for _, u := range updates {
			if u.SessionUpdate == SessionUpdateToolCallUpdate {
				if _, ok := u.Meta["subagent"]; ok {
					t.Fatalf("update %+v carries _meta.subagent with no subagent file present", u)
				}
			}
		}
	})

	t.Run("with subagent file", func(t *testing.T) {
		dir := t.TempDir()
		path := copyToTemp(t, dir, "s1", raw)
		subDir := filepath.Join(dir, "s1", "subagents")
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			t.Fatalf("mkdir subagents dir: %v", err)
		}
		subFile := filepath.Join(subDir, "agent-abc123.jsonl")
		if err := os.WriteFile(subFile, []byte(`{"type":"user","isSidechain":true,"agentId":"abc123"}`+"\n"), 0o644); err != nil {
			t.Fatalf("write subagent file: %v", err)
		}

		updates, _, _, err := r.Read(path, Cursor{})
		if err != nil {
			t.Fatalf("Read: %v", err)
		}

		var found bool
		for _, u := range updates {
			if u.SessionUpdate != SessionUpdateToolCallUpdate {
				continue
			}
			if u.Meta["subagent"] == "abc123" {
				found = true
			}
		}
		if !found {
			t.Fatalf("no tool_call_update carried _meta.subagent==abc123: %+v", updates)
		}
	})
}

// TestClaudeUnknownOriginLogsOnce: an unknown origin.kind is
// reported once per distinct value, not once per record.
func TestClaudeUnknownOriginLogsOnce(t *testing.T) {
	raw, err := os.ReadFile(fixturePath("unknown_origin"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := copyToTemp(t, dir, "s1", raw)

	var mu sync.Mutex
	var calls []string
	r := NewClaude(func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, msg)
	})

	updates, _, _, err := r.Read(path, Cursor{})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(updates) != 0 {
		t.Fatalf("got %d updates, want 0 (both records have an unknown origin.kind)", len(updates))
	}
	if len(calls) != 1 {
		t.Fatalf("logf called %d times, want 1: %v", len(calls), calls)
	}
}

// TestClaudePackageReaderLogsUnknownOnce: the package-level claude reader
// (For("claude")) logs an unknown origin.kind exactly once through the
// default slog logger, as a WARN.
func TestClaudePackageReaderLogsUnknownOnce(t *testing.T) {
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	var buf lockedBuffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))

	raw, err := os.ReadFile(fixturePath("unknown_origin"))
	if err != nil {
		t.Fatal(err)
	}
	// Use a kind unique to this test so the package reader's shared
	// once-per-kind memory cannot hide the log line.
	raw = bytes.ReplaceAll(raw, []byte("weird-thing"), []byte("pkg-reader-unknown-kind"))
	path := copyToTemp(t, t.TempDir(), "s1", raw)

	r := For("claude")
	if r == nil {
		t.Fatal(`For("claude") returned nil`)
	}
	if _, _, _, err := r.Read(path, Cursor{}); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if _, _, _, err := r.Read(path, Cursor{}); err != nil {
		t.Fatalf("Read: %v", err)
	}

	out := buf.String()
	if n := strings.Count(out, "pkg-reader-unknown-kind"); n != 1 {
		t.Fatalf("logged %d times, want 1: %s", n, out)
	}
	if !strings.Contains(out, "level=WARN") {
		t.Fatalf("log output has no level=WARN: %s", out)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestClaudeReadNeverCarriesToolOutputOrRawInput covers the parent spec's
// common rule: rawInput and tool output never ride Read's updates — only
// Tool() serves them, on tap.
func TestClaudeReadNeverCarriesToolOutputOrRawInput(t *testing.T) {
	r := NewClaude(nil)
	for _, fixture := range allFixtureNames(t) {
		t.Run(fixture, func(t *testing.T) {
			raw, err := os.ReadFile(fixturePath(fixture))
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			setupSubagentDir(t, dir, "s1", fixture)
			path := copyToTemp(t, dir, "s1", raw)

			updates, _, _, err := r.Read(path, Cursor{})
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			for _, u := range updates {
				if u.RawInput != nil {
					t.Errorf("update %s carries RawInput from Read", u.ID)
				}
				if u.SessionUpdate == SessionUpdateToolCallUpdate && u.Content != nil {
					t.Errorf("update %s (tool_call_update) carries Content from Read", u.ID)
				}
			}
		})
	}
}

func allFixtureNames(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("testdata", "claude"))
	if err != nil {
		t.Fatalf("read testdata dir: %v", err)
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if filepath.Ext(name) != ".jsonl" || strings.HasSuffix(name, ".golden.jsonl") {
			continue
		}
		names = append(names, name[:len(name)-len(".jsonl")])
	}
	return names
}

// equalUpdates compares two update slices by their JSON encoding, so map
// key order and other incidental Go differences don't cause false failures.
func equalUpdates(t *testing.T, a, b []Update) bool {
	t.Helper()
	return bytes.Equal(marshalUpdates(t, a), marshalUpdates(t, b))
}

// setupSubagentDir mirrors subagent_task.jsonl's expectations (see
// TestClaudeSubagentLink) into dir/sid/subagents so a chunking-independence
// pass over that fixture behaves identically to a single full read.
func setupSubagentDir(t *testing.T, dir, sid, fixture string) {
	t.Helper()
	if fixture != "subagent_task" {
		return
	}
	subDir := filepath.Join(dir, sid, "subagents")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir subagents dir: %v", err)
	}
	subFile := filepath.Join(subDir, "agent-abc123.jsonl")
	if err := os.WriteFile(subFile, []byte(`{"type":"user","isSidechain":true,"agentId":"abc123"}`+"\n"), 0o644); err != nil {
		t.Fatalf("write subagent file: %v", err)
	}
}

func TestClaudeChunkingIndependent(t *testing.T) {
	r := NewClaude(nil)
	for _, fixture := range allFixtureNames(t) {
		t.Run(fixture, func(t *testing.T) {
			raw, err := os.ReadFile(fixturePath(fixture))
			if err != nil {
				t.Fatalf("read fixture: %v", err)
			}

			base := t.TempDir()
			fullDir := filepath.Join(base, "full")
			incDir := filepath.Join(base, "inc")
			if err := os.MkdirAll(fullDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(incDir, 0o755); err != nil {
				t.Fatal(err)
			}
			setupSubagentDir(t, fullDir, "s1", fixture)
			setupSubagentDir(t, incDir, "s1", fixture)

			fullPath := copyToTemp(t, fullDir, "s1", raw)
			want, _, _, err := r.Read(fullPath, Cursor{})
			if err != nil {
				t.Fatalf("full Read: %v", err)
			}

			incPath := filepath.Join(incDir, "s1.jsonl")
			var got []Update
			cur := Cursor{}
			for n := 0; n <= len(raw); n++ {
				if err := os.WriteFile(incPath, raw[:n], 0o644); err != nil {
					t.Fatalf("write incremental byte cut: %v", err)
				}
				ups, next, _, err := r.Read(incPath, cur)
				if err != nil {
					t.Fatalf("incremental Read at byte %d: %v", n, err)
				}
				got = append(got, ups...)
				cur = next
			}

			if !equalUpdates(t, got, want) {
				t.Fatalf("chunking-dependent output for %s:\n full: %s\n incremental: %s",
					fixture, marshalUpdates(t, want), marshalUpdates(t, got))
			}
		})
	}
}

func TestClaudePartialLineNotConsumed(t *testing.T) {
	line1 := `{"type":"user","uuid":"u1","timestamp":"2024-01-01T00:00:00.000Z","origin":{"kind":"human"},"message":{"role":"user","content":"first"}}` + "\n"
	line2Full := `{"type":"user","uuid":"u2","timestamp":"2024-01-01T00:00:01.000Z","origin":{"kind":"human"},"message":{"role":"user","content":"second"}}` + "\n"
	line2Partial := line2Full[:len(line2Full)-20] // cut mid-line, no trailing newline

	dir := t.TempDir()
	path := filepath.Join(dir, "s1.jsonl")
	if err := os.WriteFile(path, []byte(line1+line2Partial), 0o644); err != nil {
		t.Fatal(err)
	}

	r := NewClaude(nil)
	updates, next, reset, err := r.Read(path, Cursor{})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if reset {
		t.Fatalf("unexpected reset")
	}
	if len(updates) != 1 {
		t.Fatalf("got %d updates, want 1 (only the complete line)", len(updates))
	}
	if next.Offset != int64(len(line1)) {
		t.Fatalf("next.Offset = %d, want %d (start of the partial line)", next.Offset, len(line1))
	}

	// Complete the second line and read again from the returned cursor.
	if err := os.WriteFile(path, []byte(line1+line2Full), 0o644); err != nil {
		t.Fatal(err)
	}
	updates2, _, _, err := r.Read(path, next)
	if err != nil {
		t.Fatalf("second Read: %v", err)
	}
	if len(updates2) != 1 {
		t.Fatalf("got %d updates from the completed line, want 1", len(updates2))
	}
}

func TestClaudeTruncationResets(t *testing.T) {
	raw, err := os.ReadFile(fixturePath("human"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := copyToTemp(t, dir, "s1", raw)

	r := NewClaude(nil)
	updates, _, reset, err := r.Read(path, Cursor{Offset: int64(len(raw)) + 1000})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !reset {
		t.Fatalf("reset = false, want true when Cursor.Offset exceeds file size")
	}
	if len(updates) != 1 {
		t.Fatalf("got %d updates after reset, want 1 (re-read from 0)", len(updates))
	}
}

// TestClaudeRegrowPastCursorResets: a file truncated and regrown past the
// cursor (or replaced at the same path) between two reads is no longer the
// stream the cursor points into, even though it isn't shorter than Offset.
func TestClaudeRegrowPastCursorResets(t *testing.T) {
	first := `{"type":"user","timestamp":"2024-01-01T00:00:00.000Z","origin":{"kind":"human"},"message":{"role":"user","content":"old session"}}` + "\n"
	replaced := `{"type":"user","timestamp":"2024-01-02T00:00:00.000Z","origin":{"kind":"human"},"message":{"role":"user","content":"new session, one"}}` + "\n" +
		`{"type":"user","timestamp":"2024-01-02T00:00:01.000Z","origin":{"kind":"human"},"message":{"role":"user","content":"new session, two"}}` + "\n"

	dir := t.TempDir()
	path := filepath.Join(dir, "s1.jsonl")
	if err := os.WriteFile(path, []byte(first), 0o644); err != nil {
		t.Fatal(err)
	}
	r := NewClaude(nil)
	_, cur, _, err := r.Read(path, Cursor{})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	if err := os.WriteFile(path, []byte(replaced), 0o644); err != nil {
		t.Fatal(err)
	}
	got, next, reset, err := r.Read(path, cur)
	if err != nil {
		t.Fatalf("Read after regrow: %v", err)
	}
	if !reset {
		t.Fatalf("reset = false after the file was replaced by a longer one")
	}
	want, wantNext, _, _ := r.Read(path, Cursor{})
	if !equalUpdates(t, got, want) {
		t.Fatalf("updates after reset:\n got: %s\nwant: %s", marshalUpdates(t, got), marshalUpdates(t, want))
	}
	if next.Offset != wantNext.Offset {
		t.Errorf("next.Offset = %d, want %d", next.Offset, wantNext.Offset)
	}

	// A cursor without a fingerprint (written before it existed) keeps the
	// size-only check.
	if _, _, reset, _ := r.Read(path, Cursor{Offset: cur.Offset}); reset {
		t.Errorf("reset = true for a cursor with no fingerprint")
	}
}

func TestClaudeConcurrentUse(t *testing.T) {
	raw, err := os.ReadFile(fixturePath("tool_detail"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := copyToTemp(t, dir, "s1", raw)

	r := NewClaude(nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, _, _, err := r.Read(path, Cursor{}); err != nil {
				t.Errorf("Read: %v", err)
			}
			if _, err := r.Tool(path, "toolu_edit"); err != nil {
				t.Errorf("Tool: %v", err)
			}
		})
	}
	wg.Wait()
}

func TestClaudeTool(t *testing.T) {
	path := fixturePath("tool_detail")
	r := NewClaude(nil)

	t.Run("Edit", func(t *testing.T) {
		u, err := r.Tool(path, "toolu_edit")
		if err != nil {
			t.Fatalf("Tool: %v", err)
		}
		if u.Title != "a.go" {
			t.Errorf("Title = %q, want %q", u.Title, "a.go")
		}
		if u.Kind != KindEdit {
			t.Errorf("Kind = %q, want %q", u.Kind, KindEdit)
		}
		if u.Status != StatusCompleted {
			t.Errorf("Status = %q, want %q", u.Status, StatusCompleted)
		}
		diff := findDiff(u.Content)
		if diff == nil {
			t.Fatalf("no diff content in %+v", u.Content)
		}
		if diff.Path != "/tmp/a.go" || diff.OldText != "foo" || diff.NewText != "bar" {
			t.Errorf("diff = %+v, want path=/tmp/a.go old=foo new=bar", diff)
		}
	})

	t.Run("Write null originalFile", func(t *testing.T) {
		u, err := r.Tool(path, "toolu_write")
		if err != nil {
			t.Fatalf("Tool: %v", err)
		}
		diff := findDiff(u.Content)
		if diff == nil {
			t.Fatalf("no diff content in %+v", u.Content)
		}
		if diff.Path != "/tmp/b.go" || diff.OldText != "" || diff.NewText != "package b\n" {
			t.Errorf("diff = %+v, want path=/tmp/b.go old=\"\" new=\"package b\\n\"", diff)
		}
	})

	t.Run("Write non-null originalFile", func(t *testing.T) {
		u, err := r.Tool(path, "toolu_write2")
		if err != nil {
			t.Fatalf("Tool: %v", err)
		}
		diff := findDiff(u.Content)
		if diff == nil {
			t.Fatalf("no diff content in %+v", u.Content)
		}
		if diff.OldText != "package d_old\n" || diff.NewText != "package d\n" {
			t.Errorf("diff = %+v, want old=package d_old new=package d", diff)
		}
	})

	t.Run("Bash string result no diff", func(t *testing.T) {
		u, err := r.Tool(path, "toolu_bash")
		if err != nil {
			t.Fatalf("Tool: %v", err)
		}
		if u.Title != "build" {
			t.Errorf("Title = %q, want %q", u.Title, "build")
		}
		if u.Kind != KindExecute {
			t.Errorf("Kind = %q, want %q", u.Kind, KindExecute)
		}
		if findDiff(u.Content) != nil {
			t.Errorf("Bash should carry no diff content: %+v", u.Content)
		}
		text := findText(u.Content)
		if text != "build ok" {
			t.Errorf("output text = %q, want %q", text, "build ok")
		}
	})

	t.Run("MultiEdit joins with blank lines", func(t *testing.T) {
		u, err := r.Tool(path, "toolu_multi")
		if err != nil {
			t.Fatalf("Tool: %v", err)
		}
		diff := findDiff(u.Content)
		if diff == nil {
			t.Fatalf("no diff content in %+v", u.Content)
		}
		if diff.OldText != "one\n\ntwo" || diff.NewText != "1\n\n2" {
			t.Errorf("diff = %+v, want old=%q new=%q", diff, "one\n\ntwo", "1\n\n2")
		}
	})

	t.Run("unknown id", func(t *testing.T) {
		_, err := r.Tool(path, "does-not-exist")
		if !errors.Is(err, ErrToolNotFound) {
			t.Fatalf("err = %v, want ErrToolNotFound", err)
		}
	})
}

// TestClaudeToolFailedEditHasNoDiff: a failed or denied edit changed
// nothing, so its detail carries the error output and no diff — a diff
// built from the input would read as if it had been applied.
func TestClaudeToolFailedEditHasNoDiff(t *testing.T) {
	path := fixturePath("tool_errors")
	r := NewClaude(nil)

	for _, tc := range []struct {
		name, id, wantText string
	}{
		{"Edit", "toolu_edit_err", "<tool_use_error>String to replace not found in file.\nString: foo</tool_use_error>"},
		{"MultiEdit", "toolu_multi_err", "<tool_use_error>File has not been read yet. Read it first before writing to it.</tool_use_error>"},
		{"Write with string toolUseResult", "toolu_write_err", "The user doesn't want to proceed with this tool use. The tool use was rejected."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, err := r.Tool(path, tc.id)
			if err != nil {
				t.Fatalf("Tool: %v", err)
			}
			if u.Status != StatusFailed {
				t.Errorf("Status = %q, want %q", u.Status, StatusFailed)
			}
			if got := findText(u.Content); got != tc.wantText {
				t.Errorf("output text = %q, want %q", got, tc.wantText)
			}
			if d := findDiff(u.Content); d != nil {
				t.Errorf("failed call carries a diff: %+v", d)
			}
		})
	}

	// Without toolUseResult the original file is unknown, so a diff from
	// the input would show an overwrite as a creation.
	t.Run("Write without toolUseResult", func(t *testing.T) {
		u, err := r.Tool(path, "toolu_write_nores")
		if err != nil {
			t.Fatalf("Tool: %v", err)
		}
		if u.Status != StatusCompleted {
			t.Errorf("Status = %q, want %q", u.Status, StatusCompleted)
		}
		if d := findDiff(u.Content); d != nil {
			t.Errorf("Write without toolUseResult carries a diff: %+v", d)
		}
		if got := findText(u.Content); got != "File created successfully at: /tmp/e.go" {
			t.Errorf("output text = %q", got)
		}
	})
}

func findDiff(cs []Content) *Content {
	for i := range cs {
		if cs[i].Type == "diff" {
			return &cs[i]
		}
	}
	return nil
}

func findText(cs []Content) string {
	for _, c := range cs {
		if c.Type == "content" && c.Content != nil {
			return c.Content.Text
		}
	}
	return ""
}

// TestClaudeSystemReminderOrigin: a standalone <system-reminder> user record
// with no origin is a harness-injected turn, not a dropped line — it carries
// origin "system-reminder" and the id of the record it was appended to. The
// fixture's reminder record is isMeta: true, the shape real transcripts carry.
func TestClaudeSystemReminderOrigin(t *testing.T) {
	raw, err := os.ReadFile(fixturePath("system_reminder"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	path := copyToTemp(t, t.TempDir(), "s1", raw)

	got, _, _, err := NewClaude(nil).Read(path, Cursor{})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	var reminders, owners []Update
	for _, u := range got {
		if u.SessionUpdate != SessionUpdateUserMessageChunk {
			continue
		}
		if u.Meta["origin"] == "system-reminder" {
			reminders = append(reminders, u)
		} else if _, ok := u.Meta["origin"]; !ok {
			owners = append(owners, u)
		}
	}

	if len(reminders) != 1 {
		t.Fatalf("got %d system-reminder chunks, want 1: %+v", len(reminders), got)
	}
	r := reminders[0]
	if r.Meta["parentId"] != "s1" {
		t.Errorf("reminder parentId = %v, want s1", r.Meta["parentId"])
	}
	if _, ok := r.Meta["entryId"]; ok {
		t.Errorf("injected chunk carries entryId: %+v", r.Meta)
	}
	if text := findText(r.Content); !strings.Contains(text, "ignore me") {
		t.Errorf("reminder text = %q, want the <system-reminder> body", text)
	}

	if len(owners) != 1 {
		t.Fatalf("got %d owner chunks, want 1: %+v", len(owners), got)
	}
	if got := owners[0].Meta["entryId"]; got != "u1" {
		t.Errorf("owner chunk entryId = %v, want u1", got)
	}
}

// TestClaudeTaskNotificationTurnOrigin: older Claude Code writes the wake-up
// notice with no origin at all, marking it only with turnOrigin. It reads the
// third record of the legacy_no_origin fixture, whose content is deliberately
// plain text, so the content-prefix clause of the same case cannot match: only
// turnOrigin can produce the origin. (task_notification_legacy keeps the real
// <task-notification> envelope with no origin, which pins the prefix clause.)
func TestClaudeTaskNotificationTurnOrigin(t *testing.T) {
	raw, err := os.ReadFile(fixturePath("legacy_no_origin"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	path := copyToTemp(t, t.TempDir(), "s1", raw)

	got, _, _, err := NewClaude(nil).Read(path, Cursor{})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	var notifications []Update
	for _, u := range got {
		if u.SessionUpdate == SessionUpdateUserMessageChunk && u.Meta["origin"] == "task-notification" {
			notifications = append(notifications, u)
		}
	}
	if len(notifications) != 1 {
		t.Fatalf("got %d task-notification chunks, want 1: %+v", len(notifications), got)
	}
	if text := findText(notifications[0].Content); !strings.Contains(text, "build finished") {
		t.Errorf("notification text = %q", text)
	}
	if _, ok := notifications[0].Meta["entryId"]; ok {
		t.Errorf("injected chunk carries entryId: %+v", notifications[0].Meta)
	}
}

// TestClaudeIsMetaOtherDropped: an isMeta record with plain text is not a
// prompt and not a harness envelope, so it emits nothing at all.
func TestClaudeIsMetaOtherDropped(t *testing.T) {
	line := `{"type":"user","uuid":"i1","parentUuid":"u1","timestamp":"2024-01-01T00:00:00.000Z","isMeta":true,"message":{"role":"user","content":"pasted context"}}` + "\n"

	dir := t.TempDir()
	path := filepath.Join(dir, "s1.jsonl")
	if err := os.WriteFile(path, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	got, _, _, err := NewClaude(nil).Read(path, Cursor{})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d updates, want 0 for an isMeta record that is no harness envelope: %+v", len(got), got)
	}
}

func TestClaudeCompactSummary(t *testing.T) {
	raw, err := os.ReadFile(fixturePath("compact_summary"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	path := copyToTemp(t, t.TempDir(), "s1", raw)

	got, _, _, err := NewClaude(nil).Read(path, Cursor{})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d updates, want 1: %+v", len(got), got)
	}
	u := got[0]
	if u.SessionUpdate != SessionUpdateUserMessageChunk || u.Meta["origin"] != "claude-compaction" {
		t.Fatalf("update = %+v, want user chunk with origin claude-compaction", u)
	}
	b, _ := json.Marshal(u)
	if !bytes.Contains(b, []byte("we refactored the parser")) {
		t.Fatalf("summary text missing: %s", b)
	}
}
