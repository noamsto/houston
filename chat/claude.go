package chat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrToolNotFound is returned by Tool when no tool_use with the requested id
// appears in the file.
var ErrToolNotFound = errors.New("chat: tool call not found")

// claude reads a Claude Code transcript (~/.claude/projects/<slug>/<sid>.jsonl).
// The record mapping is measured in
// docs/superpowers/specs/2026-09-27-mobile-chat-and-dispatcher-home.md.
type claude struct {
	logf func(string)

	mu        sync.Mutex
	seenKinds map[string]bool
}

// NewClaude returns a claude-code Reader. logf, if non-nil, is called once
// per distinct unknown user origin.kind ever seen by this Reader.
func NewClaude(logf func(string)) Reader {
	return &claude{logf: logf}
}

// claudeReader logs through the default slog logger, which main installs,
// so an unknown transcript shape shows up in houston's log.
var claudeReader Reader = NewClaude(func(msg string) { slog.Warn(msg) })

var readers = map[string]Reader{
	"claude":      claudeReader,
	"claude-code": claudeReader,
	"pi":          piReader,
}

func (c *claude) Engine() string { return "claude-code" }

// claudeRecord is one decoded JSONL line. Fields the reader doesn't use are
// left out; an unrecognized field or top-level type is simply dropped, not
// an error.
type claudeRecord struct {
	Type             string          `json:"type"`
	UUID             string          `json:"uuid"`
	ParentUUID       string          `json:"parentUuid"`
	Timestamp        string          `json:"timestamp"`
	IsSidechain      bool            `json:"isSidechain"`
	IsMeta           bool            `json:"isMeta"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	TurnOrigin       string          `json:"turnOrigin"`
	Message          *claudeMessage  `json:"message"`
	Origin           *claudeOrigin   `json:"origin"`
	Attachment       *claudeAttach   `json:"attachment"`
	ToolUseResult    json.RawMessage `json:"toolUseResult"`
	Operation        string          `json:"operation"`
	Content          json.RawMessage `json:"content"` // queue-operation: string, else ignored
}

type claudeOrigin struct {
	Kind string `json:"kind"`
}

type claudeAttach struct {
	Type        string `json:"type"`
	CommandMode string `json:"commandMode"`
	Prompt      string `json:"prompt"`
}

type claudeMessage struct {
	ID      string          `json:"id"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"` // string, or []claudeBlock
}

type claudeBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`   // tool_use id
	Name      string          `json:"name"` // tool name
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"` // tool_result body: string, or []claudeBlock of text blocks
	IsError   bool            `json:"is_error"`
}

// claudeToolUseResult is the subset of toolUseResult shapes the reader
// interprets (Agent's agentId; Write's originalFile/content/filePath).
type claudeToolUseResult struct {
	AgentID      string  `json:"agentId"`
	FilePath     string  `json:"filePath"`
	OriginalFile *string `json:"originalFile"`
	Content      string  `json:"content"`
}

func (c *claude) Read(path string, from Cursor) (updates []Update, next Cursor, reset bool, err error) {
	dir := filepath.Dir(path)
	sid := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return readLines(path, from, func(line []byte, off int64) []Update {
		return c.decodeLine(line, off, dir, sid)
	})
}

func (c *claude) decodeLine(line []byte, lineOffset int64, dir, sid string) []Update {
	var rec claudeRecord
	if err := json.Unmarshal(line, &rec); err != nil {
		return nil // malformed line: skipped, but already consumed by the caller
	}
	if rec.IsSidechain {
		return nil
	}

	ts := parseClaudeTS(rec.Timestamp)
	n := 0
	nextID := func() string {
		id := fmt.Sprintf("%d:%d", lineOffset, n)
		n++
		return id
	}

	switch rec.Type {
	case "user":
		return c.decodeUser(rec, ts, nextID, dir, sid)
	case "assistant":
		return decodeAssistant(rec, ts, nextID)
	case "attachment":
		return decodeAttachment(rec, ts, nextID)
	case "queue-operation":
		return decodeQueueOperation(rec, ts, nextID)
	default:
		return nil
	}
}

func (c *claude) decodeUser(rec claudeRecord, ts int64, nextID func() string, dir, sid string) []Update {
	if rec.Message == nil {
		return nil
	}

	text, blocks, isArray, ok := decodeClaudeContent(rec.Message.Content)
	if !ok {
		return nil
	}

	// An isMeta record is never a prompt: the only shape it can emit is a
	// harness envelope, and anything else is dropped.
	if rec.IsMeta {
		t, k := joinTextBlocks(text, blocks, isArray)
		if !k {
			return nil
		}
		if origin, harness := harnessEnvelope(rec, t); harness {
			return []Update{userChunk(nextID(), ts, t, userMeta(origin, "", rec.ParentUUID))}
		}
		return nil
	}

	if rec.IsCompactSummary {
		t, k := joinTextBlocks(text, blocks, isArray)
		if !k {
			return nil
		}
		return []Update{userChunk(nextID(), ts, t, userMeta("claude-compaction", rec.UUID, ""))}
	}

	if isArray {
		var ups []Update
		for _, b := range blocks {
			if b.Type != "tool_result" {
				continue
			}
			ups = append(ups, c.toolResultUpdate(b, rec, ts, nextID(), dir, sid))
		}
		if len(ups) > 0 {
			return ups
		}
	}

	if rec.Origin != nil {
		switch rec.Origin.Kind {
		case "human":
			t, k := joinTextBlocks(text, blocks, isArray)
			if !k {
				return nil
			}
			return []Update{userChunk(nextID(), ts, t, userMeta("", rec.UUID, ""))}
		case "task-notification":
			t, k := joinTextBlocks(text, blocks, isArray)
			if !k {
				return nil
			}
			return []Update{userChunk(nextID(), ts, t, userMeta("task-notification", "", rec.ParentUUID))}
		default:
			c.logOnce(rec.Origin.Kind)
			return nil
		}
	}

	// Older Claude Code writes no origin. A human prompt is then plain text not
	// starting with "<"; a harness-injected record is a harness envelope (see
	// harnessEnvelope). Any other "<"-prefixed text is a shape the reader
	// doesn't know.
	t, ok := joinTextBlocks(text, blocks, isArray)
	if !ok {
		return nil
	}
	if origin, harness := harnessEnvelope(rec, t); harness {
		return []Update{userChunk(nextID(), ts, t, userMeta(origin, "", rec.ParentUUID))}
	}
	if strings.HasPrefix(t, "<") {
		c.logOnce("prefix:" + prefixTag(t))
		return nil
	}
	return []Update{userChunk(nextID(), ts, t, userMeta("", rec.UUID, ""))}
}

// harnessEnvelope reports whether a record with no origin.kind is
// harness-injected, and which origin names it. Only two shapes exist: a
// <task-notification> block (or turnOrigin "task_notification", the same
// wake-up marked only there) and a <system-reminder> block. It is shared by
// the isMeta records and the legacy no-origin ones.
func harnessEnvelope(rec claudeRecord, t string) (origin string, harness bool) {
	switch {
	case rec.TurnOrigin == "task_notification" || strings.HasPrefix(t, "<task-notification"):
		return "task-notification", true
	case strings.HasPrefix(t, "<system-reminder"):
		return "system-reminder", true
	}
	return "", false
}

// prefixTag names a "<"-prefixed text the reader doesn't know, for logOnce:
// its leading tag, e.g. <some-tag> from "<some-tag>body".
func prefixTag(t string) string {
	tag, _, _ := strings.Cut(t, ">")
	if i := strings.IndexAny(tag, " \t\n<"); i > 0 {
		tag = tag[:i]
	}
	return tag
}

func (c *claude) toolResultUpdate(b claudeBlock, rec claudeRecord, ts int64, id string, dir, sid string) Update {
	status := StatusCompleted
	if b.IsError {
		status = StatusFailed
	}

	// Tool output never rides Read's updates (only Tool() serves it, on
	// tap) — see the "common rules" in the parent spec.
	u := Update{
		ID:            id,
		TS:            ts,
		SessionUpdate: SessionUpdateToolCallUpdate,
		ToolCallID:    b.ToolUseID,
		Status:        status,
	}

	if len(rec.ToolUseResult) > 0 {
		var tr claudeToolUseResult
		if err := json.Unmarshal(rec.ToolUseResult, &tr); err == nil && tr.AgentID != "" {
			if subagentFileExists(dir, sid, tr.AgentID) {
				u.Meta = map[string]any{"subagent": tr.AgentID}
			}
		}
	}

	return u
}

func decodeAssistant(rec claudeRecord, ts int64, nextID func() string) []Update {
	if rec.Message == nil {
		return nil
	}
	_, blocks, isArray, ok := decodeClaudeContent(rec.Message.Content)
	if !ok || !isArray {
		return nil
	}

	var ups []Update
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text == "" {
				continue
			}
			ups = append(ups, Update{
				ID:            nextID(),
				TS:            ts,
				SessionUpdate: SessionUpdateAgentMessageChunk,
				Content:       []Content{textContent(b.Text)},
				Meta:          map[string]any{"messageId": rec.Message.ID},
			})
		case "tool_use":
			ups = append(ups, Update{
				ID:            nextID(),
				TS:            ts,
				SessionUpdate: SessionUpdateToolCall,
				ToolCallID:    b.ID,
				Status:        StatusInProgress,
				Title:         ToolTitle(b.Name, b.Input),
				Kind:          ToolKind(b.Name),
				Locations:     toolLocations(b.Input),
				Meta:          map[string]any{"tool": b.Name, "messageId": rec.Message.ID},
			})
		case "thinking":
			// dropped
		}
	}
	return ups
}

func decodeAttachment(rec claudeRecord, ts int64, nextID func() string) []Update {
	a := rec.Attachment
	if a == nil || a.Type != "queued_command" || a.CommandMode != "prompt" {
		return nil
	}
	return []Update{userChunk(nextID(), ts, a.Prompt, userMeta("", rec.UUID, ""))}
}

// decodeQueueOperation maps Claude's input-queue log rows so Chat can tell a
// message waiting in the engine from a lost one. Text rides only enqueue and
// remove; background-task notifications already render via their attachment.
func decodeQueueOperation(rec claudeRecord, ts int64, nextID func() string) []Update {
	switch rec.Operation {
	case "enqueue", "dequeue", "remove", "popAll":
	default:
		return nil
	}
	up := Update{
		ID:            nextID(),
		TS:            ts,
		SessionUpdate: SessionUpdateQueueOperation,
		Meta:          map[string]any{"operation": rec.Operation},
	}
	if rec.Operation != "enqueue" && rec.Operation != "remove" {
		return []Update{up}
	}
	var text string
	if json.Unmarshal(rec.Content, &text) != nil {
		return []Update{up}
	}
	up.Content = []Content{textContent(text)}
	return []Update{up}
}

func (c *claude) logOnce(kind string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seenKinds == nil {
		c.seenKinds = map[string]bool{}
	}
	if c.seenKinds[kind] {
		return
	}
	c.seenKinds[kind] = true
	if c.logf != nil {
		c.logf(fmt.Sprintf("chat: dropping user record with unknown origin.kind %q", kind))
	}
}

func (c *claude) Tool(path, toolCallID string) (*Update, error) {
	data, err := os.ReadFile(path) //nolint:gosec // transcript path is agent-supplied via hook state (not a request); reading it is the feature
	if err != nil {
		return nil, err
	}

	var (
		found  bool
		name   string
		input  json.RawMessage
		ts     int64
		result *claudeBlock
		tr     claudeToolUseResult
	)

	for line := range bytes.SplitSeq(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var rec claudeRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			continue
		}
		if rec.IsSidechain || rec.Message == nil {
			continue
		}

		switch rec.Type {
		case "assistant":
			_, blocks, isArray, ok := decodeClaudeContent(rec.Message.Content)
			if !ok || !isArray {
				continue
			}
			for _, b := range blocks {
				if b.Type == "tool_use" && b.ID == toolCallID {
					found = true
					name = b.Name
					input = b.Input
					ts = parseClaudeTS(rec.Timestamp)
				}
			}
		case "user":
			_, blocks, isArray, ok := decodeClaudeContent(rec.Message.Content)
			if !ok || !isArray {
				continue
			}
			for _, b := range blocks {
				if b.Type == "tool_result" && b.ToolUseID == toolCallID {
					blk := b
					result = &blk
					if len(rec.ToolUseResult) > 0 {
						_ = json.Unmarshal(rec.ToolUseResult, &tr)
					}
				}
			}
		}
	}

	if !found {
		return nil, ErrToolNotFound
	}

	u := &Update{
		TS:         ts,
		ToolCallID: toolCallID,
		Title:      ToolTitle(name, input),
		Kind:       ToolKind(name),
		RawInput:   input,
		Locations:  toolLocations(input),
		Meta:       map[string]any{"tool": name},
	}

	if result == nil {
		u.SessionUpdate = SessionUpdateToolCall
		u.Status = StatusInProgress
		return u, nil
	}

	u.SessionUpdate = SessionUpdateToolCallUpdate
	if result.IsError {
		u.Status = StatusFailed
	} else {
		u.Status = StatusCompleted
	}
	u.Content = toolResultContent(result.Content)
	if result.IsError {
		// A failed or denied edit changed nothing; its output is the error.
		return u, nil
	}
	if diff := buildDiff(name, input, tr); diff != nil {
		u.Content = append(u.Content, *diff)
	}

	return u, nil
}

func buildDiff(name string, input json.RawMessage, tr claudeToolUseResult) *Content {
	switch name {
	case "Edit":
		var in struct {
			FilePath  string `json:"file_path"`
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		}
		if json.Unmarshal(input, &in) != nil {
			return nil
		}
		return &Content{Type: "diff", Path: in.FilePath, OldText: in.OldString, NewText: in.NewString}
	case "MultiEdit":
		var in struct {
			FilePath string `json:"file_path"`
			Edits    []struct {
				OldString string `json:"old_string"`
				NewString string `json:"new_string"`
			} `json:"edits"`
		}
		if json.Unmarshal(input, &in) != nil {
			return nil
		}
		olds := make([]string, len(in.Edits))
		news := make([]string, len(in.Edits))
		for i, e := range in.Edits {
			olds[i] = e.OldString
			news[i] = e.NewString
		}
		return &Content{Type: "diff", Path: in.FilePath, OldText: strings.Join(olds, "\n\n"), NewText: strings.Join(news, "\n\n")}
	case "Write":
		// Without toolUseResult the original file is unknown, and a diff
		// from the input alone would show an overwrite as a creation.
		if tr.FilePath == "" {
			return nil
		}
		old := ""
		if tr.OriginalFile != nil {
			old = *tr.OriginalFile
		}
		return &Content{Type: "diff", Path: tr.FilePath, OldText: old, NewText: tr.Content}
	default:
		return nil
	}
}

// decodeClaudeContent decodes a message.content field, which is either a
// plain string or an array of blocks.
func decodeClaudeContent(raw json.RawMessage) (text string, blocks []claudeBlock, isArray bool, ok bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", nil, false, false
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return "", nil, false, false
		}
		return s, nil, false, true
	case '[':
		var bs []claudeBlock
		if err := json.Unmarshal(trimmed, &bs); err != nil {
			return "", nil, true, false
		}
		return "", bs, true, true
	default:
		return "", nil, false, false
	}
}

// joinTextBlocks turns decoded content into plain text: a string passes
// through; an array must hold only text blocks (anything else fails).
func joinTextBlocks(text string, blocks []claudeBlock, isArray bool) (string, bool) {
	if !isArray {
		return text, true
	}
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			parts = append(parts, b.Text)
		case "image":
			parts = append(parts, "[image]")
		default:
			return "", false
		}
	}
	return strings.Join(parts, "\n"), true
}

// toolResultContent decodes a tool_result block's content, which is either a
// plain string or an array of text blocks.
func toolResultContent(raw json.RawMessage) []Content {
	text, blocks, isArray, ok := decodeClaudeContent(raw)
	if !ok {
		return nil
	}
	if !isArray {
		if text == "" {
			return nil
		}
		return []Content{textContent(text)}
	}
	var out []Content
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			out = append(out, textContent(b.Text))
		}
	}
	return out
}

func toolLocations(input json.RawMessage) []Location {
	if len(input) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(input, &m); err != nil {
		return nil
	}
	for _, k := range []string{"file_path", "path"} {
		if v, ok := m[k].(string); ok && v != "" {
			return []Location{{Path: v}}
		}
	}
	return nil
}

func textContent(s string) Content {
	return Content{Type: "content", Content: &ContentBlock{Type: "text", Text: s}}
}

func userChunk(id string, ts int64, text string, meta map[string]any) Update {
	return Update{
		ID:            id,
		TS:            ts,
		SessionUpdate: SessionUpdateUserMessageChunk,
		Content:       []Content{textContent(text)},
		Meta:          meta,
	}
}

// userMeta builds a user chunk's _meta. origin names a chunk that came from
// something other than the owner's typed prompt; entryId is the raw transcript
// entry id of the record the chunk came from, parentId the entry id of the
// record an injected chunk was appended to. Empty values are never written: a
// consumer compares ids, and "" must not match "".
func userMeta(origin, entryID, parentID string) map[string]any {
	m := map[string]any{}
	if origin != "" {
		m["origin"] = origin
	}
	if entryID != "" {
		m["entryId"] = entryID
	}
	if parentID != "" {
		m["parentId"] = parentID
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

func subagentFileExists(dir, sid, agentID string) bool {
	if dir == "" || sid == "" || agentID == "" {
		return false
	}
	p := filepath.Join(dir, sid, "subagents", "agent-"+agentID+".jsonl")
	info, err := os.Stat(p)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

func parseClaudeTS(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}
