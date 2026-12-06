package memory

import (
	"context"
	"strings"
)

// Mem0-style memory update events (classic extract merge ops).
const (
	MemoryEventAdd    = "ADD"
	MemoryEventUpdate = "UPDATE"
	MemoryEventDelete = "DELETE"
	MemoryEventNone   = "NONE"
)

func normalizeMemoryEvent(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case MemoryEventAdd, "CREATE", "INSERT":
		return MemoryEventAdd
	case MemoryEventUpdate, "CORRECT", "REPLACE":
		return MemoryEventUpdate
	case MemoryEventDelete, "REMOVE", "SUPPRESS":
		return MemoryEventDelete
	case MemoryEventNone, "SKIP", "NOOP":
		return MemoryEventNone
	default:
		return ""
	}
}

func MemoryEventOf(extracted ExtractedMemory) string {
	if extracted.Explain == nil {
		return MemoryEventAdd
	}
	if v, ok := extracted.Explain["memory_event"].(string); ok {
		if ev := normalizeMemoryEvent(v); ev != "" {
			return ev
		}
	}
	return MemoryEventAdd
}

func TargetMemoryIDOf(extracted ExtractedMemory) string {
	if extracted.Explain == nil {
		return ""
	}
	if v, ok := extracted.Explain["target_memory_id"].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// PrepareExtractedForPersist mutates UPDATE extracts so BuildMemoryRecord
// carries supersedes_memory_id lineage. Returns false when the extract should
// not be upserted (NONE, or governed DELETE handled separately).
// Append-only mode rewrites UPDATE/DELETE to ADD so conversational history is
// retained; governed mode keeps #94 supersession / skip-delete behavior.
func PrepareExtractedForPersist(extracted *ExtractedMemory, mode WriteMutationMode) (persist bool) {
	if extracted == nil {
		return false
	}
	if mode == WriteModeAppendOnly {
		switch MemoryEventOf(*extracted) {
		case MemoryEventNone:
			return false
		case MemoryEventDelete, MemoryEventUpdate:
			rewriteProviderEventAsAdd(extracted)
			return true
		default:
			return true
		}
	}
	if mode == WriteModeBitemporal {
		// Bitemporal conversational mode: never suppress on DELETE (rewrite to ADD),
		// but link UPDATE targets via supersedes_memory_id so prior revisions move
		// to lifecycle=superseded (still queryable with include_historical=true).
		switch MemoryEventOf(*extracted) {
		case MemoryEventNone:
			return false
		case MemoryEventDelete:
			rewriteProviderEventAsAdd(extracted)
			return true
		case MemoryEventUpdate:
			if tid := TargetMemoryIDOf(*extracted); tid != "" {
				if extracted.Explain == nil {
					extracted.Explain = map[string]any{}
				}
				extracted.Explain["assertion_kind"] = "corrective"
				extracted.Explain["supersedes_memory_id"] = tid
			}
			return true
		default:
			return true
		}
	}
	switch MemoryEventOf(*extracted) {
	case MemoryEventNone, MemoryEventDelete:
		return false
	case MemoryEventUpdate:
		if tid := TargetMemoryIDOf(*extracted); tid != "" {
			if extracted.Explain == nil {
				extracted.Explain = map[string]any{}
			}
			extracted.Explain["assertion_kind"] = "corrective"
			// Stash on a side channel BuildMemoryRecord already understands via
			// metadata merge: copy into a synthetic metadata field after build.
			extracted.Explain["supersedes_memory_id"] = tid
		}
		return true
	default:
		return true
	}
}

// ApplyDeleteMemoryEvent suppresses the targeted prior memory.
// No-op in append-only mode: conversational DELETE is persisted as ADD instead.
func ApplyDeleteMemoryEvent(ctx context.Context, store Store, tenantID, subjectID string, extracted ExtractedMemory, mode WriteMutationMode) error {
	if mode != WriteModeGoverned || store == nil || MemoryEventOf(extracted) != MemoryEventDelete {
		return nil
	}
	tid := TargetMemoryIDOf(extracted)
	if tid == "" {
		return nil
	}
	return store.SuppressMemory(ctx, tenantID, subjectID, tid)
}

// ApplyIngestSupersession marks prior memory superseded when the new record
// declares supersedes_memory_id / SupersedesID (shared by sync + async).
func ApplyIngestSupersession(ctx context.Context, store Store, record MemoryRecord) error {
	if store == nil {
		return nil
	}
	priorID := supersedesMemoryIDFromMetadata(record.Metadata)
	if priorID == "" {
		priorID = strings.TrimSpace(record.SupersedesID)
	}
	if priorID == "" || priorID == record.MemoryID {
		return nil
	}
	return store.MarkSuperseded(ctx, record.TenantID, record.SubjectID, priorID)
}
