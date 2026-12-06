package memory

import (
	"os"
	"strings"
)

// WriteMutationMode is the ingest write policy for provider extract ops.
// Conversational/core memory defaults to append-only (retaining prior history),
// while bitemporal mode (opt-in via BRAINY_CONVERSATIONAL_SUPERSESSION=true or
// metadata.supersede_updates=true) marks UPDATE targets superseded while keeping
// them queryable in historical views. Governed verticals keep full #94 ops.
type WriteMutationMode string

const (
	WriteModeAppendOnly WriteMutationMode = "append_only"
	WriteModeBitemporal WriteMutationMode = "bitemporal"
	WriteModeGoverned   WriteMutationMode = "governed"
)

// WriteMutationModeOf returns governed for any non-core vertical, bitemporal
// when conversational supersession is requested, and append-only otherwise.
func WriteMutationModeOf(req IngestRequest) WriteMutationMode {
	vertical := strings.TrimSpace(req.Vertical)
	if vertical != "" && !strings.EqualFold(vertical, VerticalCore) {
		return WriteModeGoverned
	}
	if conversationalSupersessionEnabled(req) {
		return WriteModeBitemporal
	}
	return WriteModeAppendOnly
}

func conversationalSupersessionEnabled(req IngestRequest) bool {
	if req.Metadata != nil {
		if v, ok := req.Metadata["supersede_updates"].(bool); ok {
			return v
		}
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BRAINY_CONVERSATIONAL_SUPERSESSION"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func rewriteProviderEventAsAdd(extracted *ExtractedMemory) {
	if extracted.Explain == nil {
		extracted.Explain = map[string]any{}
	}
	if tid := TargetMemoryIDOf(*extracted); tid != "" && MemoryEventOf(*extracted) == MemoryEventUpdate {
		extracted.Explain["revises_memory_id"] = tid
	}
	extracted.Explain["memory_event"] = MemoryEventAdd
	delete(extracted.Explain, "supersedes_memory_id")
}
