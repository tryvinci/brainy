package memory

import (
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Turn episodes are the verbatim tier of conversational memory: one record per
// message, kept whole, with its speaker and its position in the conversation.
//
// The legacy episode path split a message into sentences. Only the first
// sentence kept its "Speaker:" prefix, so most stored rows were unattributed
// fragments ("How have you been", "The colors really blend nicely") that
// crowded real facts out of top-k. A turn episode never loses the speaker and
// never loses a detail the extractor skipped, which is what makes the store
// answerable for questions nobody anticipated at write time.

const (
	turnEpisodeRule    = "conversation_turn"
	turnEpisodeVersion = "turn-episode-v1"

	// EpisodeModeTurn stores one verbatim episode per message.
	EpisodeModeTurn = "turn"
	// EpisodeModeSentence is the legacy sentence-split baseline.
	EpisodeModeSentence = "sentence"

	// minTurnEpisodeRunes drops pure acknowledgements ("Thanks!", "Bye!").
	minTurnEpisodeRunes = 16

	// MetadataTurnSeq orders turns within a subject. Stored as a decimal string:
	// the value exceeds float64's exact integer range once it passes through JSON.
	MetadataTurnSeq = "turn_seq"
	// MetadataSpeaker is the speaker label of a turn episode.
	MetadataSpeaker = "speaker"
)

// EpisodeMode resolves BRAINY_EPISODE_MODE. When unset, a configured extraction
// provider selects turn episodes (facts come from the model, so the sentence
// baseline only adds fragments) and the deterministic-only path keeps the
// legacy sentence baseline.
func EpisodeMode(providerConfigured bool) string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BRAINY_EPISODE_MODE"))) {
	case EpisodeModeTurn:
		return EpisodeModeTurn
	case EpisodeModeSentence:
		return EpisodeModeSentence
	}
	if providerConfigured {
		return EpisodeModeTurn
	}
	return EpisodeModeSentence
}

// splitSpeakerPrefix returns ("Ana", "I went ...") for "Ana: I went ...".
// A prefix only counts as a speaker when it is short and looks like a name, so
// "Note: remember the milk" or "http://x" are left alone.
func splitSpeakerPrefix(text string) (speaker, body string) {
	idx := strings.Index(text, ":")
	if idx <= 0 || idx > 40 {
		return "", text
	}
	head := strings.TrimSpace(text[:idx])
	rest := strings.TrimSpace(text[idx+1:])
	if head == "" || rest == "" || strings.HasPrefix(rest, "//") {
		return "", text
	}
	words := strings.Fields(head)
	if len(words) == 0 || len(words) > 3 {
		return "", text
	}
	for _, w := range words {
		r, _ := utf8.DecodeRuneInString(w)
		if !(r >= 'A' && r <= 'Z') {
			return "", text
		}
	}
	return head, rest
}

// TurnEpisodes builds one verbatim episode per message of a conversational
// ingest. baseSeq orders this ingest against the subject's other ingests; the
// message index breaks ties within it.
func TurnEpisodes(req IngestRequest, baseSeq int64) []ExtractedMemory {
	if !shouldRetainConversationEpisodes(req) {
		return nil
	}
	out := make([]ExtractedMemory, 0, len(req.Messages))
	for i, msg := range req.Messages {
		text := NormalizeText(msg.Content)
		if text == "" {
			continue
		}
		speaker, body := splitSpeakerPrefix(text)
		if utf8.RuneCountInString(body) < minTurnEpisodeRunes {
			continue
		}
		content := text
		if speaker == "" {
			speaker = strings.ToLower(strings.TrimSpace(msg.Role))
			if speaker == "" {
				speaker = "user"
			}
			content = speaker + ": " + text
		}
		out = append(out, ExtractedMemory{
			Kind:       KindFact,
			Content:    content,
			SourceText: text,
			Confidence: 0.9,
			Explain: map[string]any{
				"rule":          turnEpisodeRule,
				"primitive":     PrimitiveEpisode,
				MetadataSpeaker: speaker,
				MetadataTurnSeq: strconv.FormatInt(baseSeq+int64(i), 10),
			},
		})
	}
	return out
}

// TurnSeqBase derives a stable ordering key from when an ingest was accepted.
// Microseconds leave room for 1024 messages per ingest without colliding with
// the next one.
func TurnSeqBase(acceptedAt time.Time) int64 {
	if acceptedAt.IsZero() {
		acceptedAt = time.Now().UTC()
	}
	return acceptedAt.UnixMicro() * 1024
}

func isTurnEpisode(extracted ExtractedMemory) bool {
	if extracted.Explain == nil {
		return false
	}
	rule, _ := extracted.Explain["rule"].(string)
	return rule == turnEpisodeRule
}

// IsTurnEpisodeRecord reports whether a stored record is a verbatim turn.
func IsTurnEpisodeRecord(record MemoryRecord) bool {
	return record.ExtractionVersion == turnEpisodeVersion
}

// turnSeqOf reads the ordering key back from record metadata.
func turnSeqOf(record MemoryRecord) (int64, bool) {
	if record.Metadata == nil {
		return 0, false
	}
	switch v := record.Metadata[MetadataTurnSeq].(type) {
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n, err == nil
	case float64:
		return int64(v), true
	case int64:
		return v, true
	}
	return 0, false
}
