package embedding

import "context"

// Embedder produces dense vectors for hybrid retrieval.
// CI / default path uses LocalEmbedder (deterministic hash bag).
// Production may use ProviderEmbedder (OpenAI-compatible /v1/embeddings).
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
	Name() string
}

// BatchEmbedder embeds multiple texts in a single provider round-trip.
type BatchEmbedder interface {
	EmbedBatch(ctx context.Context, texts []string) ([][]float32, error)
}

// EmbedBatch calls EmbedBatch when supported by the embedder, otherwise falls
// back to sequential Embed calls.
func EmbedBatch(ctx context.Context, embedder Embedder, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if embedder == nil {
		embedder = Default()
	}
	if batcher, ok := embedder.(BatchEmbedder); ok {
		return batcher.EmbedBatch(ctx, texts)
	}
	out := make([][]float32, len(texts))
	for i, text := range texts {
		vec, err := embedder.Embed(ctx, text)
		if err != nil {
			return nil, err
		}
		out[i] = vec
	}
	return out, nil
}

// LocalEmbedder wraps the deterministic hash embedder.
type LocalEmbedder struct{}

func NewLocalEmbedder() LocalEmbedder {
	return LocalEmbedder{}
}

func (LocalEmbedder) Name() string { return "local-hash-v1" }

func (LocalEmbedder) Identity() Identity {
	return Identity{
		Name:       "local-hash-v1",
		Provider:   "local-hash",
		Model:      "local-hash-v1",
		Dimensions: Dim,
		Version:    "local-hash-v1@128",
	}
}

func (LocalEmbedder) Stats() Stats { return Stats{} }

func (LocalEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	return Embed(text), nil
}

func (LocalEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, text := range texts {
		out[i] = Embed(text)
	}
	return out, nil
}

// Default returns the CI-safe local embedder.
func Default() Embedder {
	return NewLocalEmbedder()
}
