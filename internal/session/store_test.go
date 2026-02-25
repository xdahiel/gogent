package session

import (
	"path/filepath"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "sessions.db")
	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore error: %v", err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})
	return store
}

func TestAddUsageAccumulates(t *testing.T) {
	store := openTestStore(t)
	ss, err := store.Create("test-model")
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}

	total, ok := store.AddUsage(ss.ID, Usage{
		PromptTokens:     10,
		CompletionTokens: 5,
		TotalTokens:      15,
		ModelCalls:       2,
	})
	if !ok {
		t.Fatalf("AddUsage returned !ok")
	}
	if total.PromptTokens != 10 || total.CompletionTokens != 5 || total.TotalTokens != 15 || total.ModelCalls != 2 {
		t.Fatalf("unexpected total after first add: %+v", total)
	}

	total, ok = store.AddUsage(ss.ID, Usage{
		PromptTokens:     3,
		CompletionTokens: 7,
		TotalTokens:      10,
		ModelCalls:       1,
	})
	if !ok {
		t.Fatalf("AddUsage returned !ok on second add")
	}
	if total.PromptTokens != 13 || total.CompletionTokens != 12 || total.TotalTokens != 25 || total.ModelCalls != 3 {
		t.Fatalf("unexpected total after second add: %+v", total)
	}

	got, ok := store.Get(ss.ID)
	if !ok {
		t.Fatalf("session not found")
	}
	if got.Accum != total {
		t.Fatalf("stored total mismatch: got=%+v want=%+v", got.Accum, total)
	}
}

func TestListIncludesAccumUsage(t *testing.T) {
	store := openTestStore(t)
	ss, err := store.Create("test-model")
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	_, _ = store.AddUsage(ss.ID, Usage{PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3, ModelCalls: 1})

	items := store.List()
	if len(items) != 1 {
		t.Fatalf("unexpected session count: %d", len(items))
	}
	if items[0].Accum.TotalTokens != 3 || items[0].Accum.ModelCalls != 1 {
		t.Fatalf("meta accum usage mismatch: %+v", items[0].Accum)
	}
}

func TestPersistenceAcrossReopen(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sessions.db")
	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore error: %v", err)
	}

	ss, err := store.Create("test-model")
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	ok := store.AppendMessages(ss.ID, schema.UserMessage("hello"), schema.AssistantMessage("world", nil))
	if !ok {
		t.Fatalf("AppendMessages failed")
	}
	record, ok := store.RecordTurnUsage(ss.ID, Usage{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3, ModelCalls: 1})
	if !ok {
		t.Fatalf("RecordTurnUsage failed")
	}
	if record.TurnIndex != 1 {
		t.Fatalf("turn index mismatch: %d", record.TurnIndex)
	}
	if !store.SetSummaryAndTrim(ss.ID, "summary text", 10) {
		t.Fatalf("SetSummaryAndTrim failed")
	}
	_ = store.Close()

	store2, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore reopen error: %v", err)
	}
	defer store2.Close()

	got, ok := store2.Get(ss.ID)
	if !ok {
		t.Fatalf("session not found after reopen")
	}
	if got.Summary != "summary text" {
		t.Fatalf("summary mismatch: %q", got.Summary)
	}
	if len(got.Messages) != 2 {
		t.Fatalf("message count mismatch: %d", len(got.Messages))
	}
	if got.Accum.TotalTokens != 3 || got.Accum.ModelCalls != 1 {
		t.Fatalf("usage mismatch: %+v", got.Accum)
	}
	if len(got.Usages) != 1 {
		t.Fatalf("usage rows mismatch: %d", len(got.Usages))
	}
	if got.Usages[0].TurnTotalTokens != 3 || got.Usages[0].SessionTotalTokens != 3 {
		t.Fatalf("usage snapshot mismatch: %+v", got.Usages[0])
	}
}

func TestRecordTurnUsageSnapshots(t *testing.T) {
	store := openTestStore(t)
	ss, err := store.Create("test-model")
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}

	first, ok := store.RecordTurnUsage(ss.ID, Usage{
		PromptTokens:     10,
		CompletionTokens: 5,
		TotalTokens:      15,
		ModelCalls:       2,
	})
	if !ok {
		t.Fatalf("RecordTurnUsage first returned !ok")
	}
	if first.TurnIndex != 1 {
		t.Fatalf("first turn index = %d, want 1", first.TurnIndex)
	}
	if first.SessionTotalTokens != 15 || first.SessionModelCalls != 2 {
		t.Fatalf("first session snapshot mismatch: %+v", first)
	}

	second, ok := store.RecordTurnUsage(ss.ID, Usage{
		PromptTokens:     3,
		CompletionTokens: 7,
		TotalTokens:      10,
		ModelCalls:       1,
	})
	if !ok {
		t.Fatalf("RecordTurnUsage second returned !ok")
	}
	if second.TurnIndex != 2 {
		t.Fatalf("second turn index = %d, want 2", second.TurnIndex)
	}
	if second.TurnTotalTokens != 10 || second.SessionTotalTokens != 25 || second.SessionModelCalls != 3 {
		t.Fatalf("second snapshot mismatch: %+v", second)
	}

	got, ok := store.Get(ss.ID)
	if !ok {
		t.Fatalf("session not found")
	}
	if got.Accum.TotalTokens != 25 || got.Accum.ModelCalls != 3 {
		t.Fatalf("accum mismatch: %+v", got.Accum)
	}
	if len(got.Usages) != 2 {
		t.Fatalf("usage count mismatch: %d", len(got.Usages))
	}
	if got.Usages[0].TurnIndex != 1 || got.Usages[1].TurnIndex != 2 {
		t.Fatalf("usage ordering mismatch: %+v", got.Usages)
	}
}
