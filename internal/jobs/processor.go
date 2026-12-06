package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"brainy/internal/embedding"
	"brainy/internal/memory"
	"brainy/internal/observability"
	"brainy/internal/pack"
)

type Processor struct {
	store     memory.Store
	extractor memory.Extractor
	embedder  embedding.Embedder
	packs     *pack.Registry
	metrics   *observability.Metrics
	now       func() time.Time
	id        func(prefix string) string
}

func NewProcessor(store memory.Store, metrics *observability.Metrics) *Processor {
	return NewProcessorWithExtractor(store, metrics, memory.NewDeterministicExtractor())
}

func NewProcessorWithExtractor(store memory.Store, metrics *observability.Metrics, extractor memory.Extractor) *Processor {
	reg, _ := pack.LoadRegistryFromDir("packs")
	if extractor == nil {
		extractor = memory.NewDeterministicExtractor()
	}
	return &Processor{
		store:     store,
		extractor: extractor,
		embedder:  embedding.Default(),
		packs:     reg,
		metrics:   metrics,
		now:       func() time.Time { return time.Now().UTC() },
		id: func(prefix string) string {
			return fmt.Sprintf("%s_%d", prefix, time.Now().UTC().UnixNano())
		},
	}
}

func (p *Processor) WithEmbedder(embedder embedding.Embedder) *Processor {
	if embedder != nil {
		p.embedder = embedder
	}
	return p
}

// extractionLeaseRenewInterval is how often a live owner extends its job
// lease. Must stay well below the store's 30s lease so provider extract
// (often 30–120s) is not reclaimed mid-call. Tests shorten this.
var extractionLeaseRenewInterval = 10 * time.Second

func (p *Processor) ProcessNext(ctx context.Context) (bool, error) {
	job, ok, err := p.store.ClaimNextExtractionJob(ctx)
	if err != nil || !ok {
		return ok, err
	}

	memory.NormalizeIngestRequest(&job.Request)
	// Provider extract/embed often exceeds the 30s job lease. Heartbeat for
	// the whole ProcessNext so a live owner is not reclaimed mid-call.
	hbCtx, hbCancel := context.WithCancel(context.Background())
	defer hbCancel()
	if fencer, ok := p.store.(memory.LeaseFencer); ok {
		_ = fencer.HeartbeatExtractionJob(ctx, job.JobID, job.LeaseOwner)
		go renewExtractionLease(hbCtx, fencer, job)
	}
	// Stamp a stable ordering key so turn episodes keep conversation order even
	// though jobs for one subject finish out of order across workers.
	if job.Request.Metadata == nil {
		job.Request.Metadata = map[string]any{}
	}
	if _, ok := job.Request.Metadata["ingest_seq"]; !ok {
		job.Request.Metadata["ingest_seq"] = strconv.FormatInt(memory.TurnSeqBase(job.CreatedAt), 10)
	}
	extracted, err := p.extractor.Extract(ctx, job.Request)
	if err != nil {
		// Fail before any upserts so a provider error cannot leave partial
		// enrichment or mutate the immutable raw_ingests payload.
		_ = p.failJob(ctx, job, err.Error())
		return true, err
	}

	mode := memory.WriteMutationModeOf(job.Request)
	persistItems := make([]memory.ExtractedMemory, 0, len(extracted))
	for _, item := range extracted {
		p.metrics.RecordExtraction()
		if memory.MemoryEventOf(item) == memory.MemoryEventDelete {
			_ = memory.ApplyDeleteMemoryEvent(ctx, p.store, job.Request.TenantID, job.Request.SubjectID, item, mode)
			if mode == memory.WriteModeGoverned {
				continue
			}
		}
		if !memory.PrepareExtractedForPersist(&item, mode) {
			continue
		}
		persistItems = append(persistItems, item)
	}

	// Batch-embed all extracted memories for this job in one provider HTTP call
	// instead of N sequential embedding requests.
	var batchVecs [][]float32
	if len(persistItems) > 1 {
		texts := make([]string, len(persistItems))
		for i, item := range persistItems {
			texts[i] = item.Content
		}
		embedder := p.embedder
		if embedder == nil {
			embedder = embedding.Default()
		}
		vecs, err := embedding.EmbedBatch(ctx, embedder, texts)
		if err != nil {
			_ = p.failJob(ctx, job, err.Error())
			return true, err
		}
		batchVecs = vecs
	}

	for idx, item := range persistItems {
		record, err := memory.BuildMemoryRecord(p.id("mem"), p.now(), job.Request, item, p.packs)
		if err != nil {
			_ = p.failJob(ctx, job, err.Error())
			return true, err
		}
		upserted, err := p.store.UpsertMemory(ctx, record)
		if err != nil {
			_ = p.failJob(ctx, job, err.Error())
			return true, err
		}
		var embErr error
		if idx < len(batchVecs) && len(batchVecs[idx]) > 0 {
			embErr = p.persistEmbeddingValues(ctx, upserted.Record, batchVecs[idx])
		} else {
			embErr = p.persistEmbedding(ctx, upserted.Record)
		}
		if embErr != nil {
			_ = p.failJob(ctx, job, embErr.Error())
			return true, embErr
		}
		p.persistEntityLinks(ctx, upserted.Record)
		p.persistEvidenceAndEvents(ctx, upserted.Record)
		// Match sync ingest: supersede older state, then project current_state
		// only when shouldReplaceCurrentState allows (no blind late-older wins).
		_ = memory.AutoSupersedePriorState(ctx, p.store, upserted.Record)
		_ = memory.ApplyIngestSupersession(ctx, p.store, upserted.Record)
		fresh := upserted.Record
		if got, err := p.store.GetMemory(ctx, fresh.TenantID, fresh.SubjectID, fresh.MemoryID); err == nil {
			fresh = got
		}
		memory.ProjectCurrentStateIfApplicable(ctx, p.store, fresh)
	}

	if err := p.completeJob(ctx, job); err != nil {
		return true, err
	}
	p.persistRuntime(ctx)
	return true, nil
}

func renewExtractionLease(ctx context.Context, fencer memory.LeaseFencer, job memory.ExtractionJob) {
	ticker := time.NewTicker(extractionLeaseRenewInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Independent of the extract ctx so a slow provider call cannot
			// cancel the SQL that keeps the lease alive. Stop only when the
			// owner is gone (reclaimed / completed / failed).
			hbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := fencer.HeartbeatExtractionJob(hbCtx, job.JobID, job.LeaseOwner)
			cancel()
			if errors.Is(err, memory.ErrLeaseLost) {
				return
			}
		}
	}
}

// completeJob uses the owner-fenced completion when the store supports it, so a
// reclaimed job cannot be committed by its old worker.
func (p *Processor) completeJob(ctx context.Context, job memory.ExtractionJob) error {
	if fencer, ok := p.store.(memory.LeaseFencer); ok {
		return fencer.CompleteExtractionJobFenced(ctx, job.JobID, job.IngestID, job.LeaseOwner)
	}
	return p.store.CompleteExtractionJob(ctx, job.JobID, job.IngestID)
}

// failJob uses the owner-fenced failure path when the store supports it.
func (p *Processor) failJob(ctx context.Context, job memory.ExtractionJob, reason string) error {
	p.persistRuntime(ctx)
	if fencer, ok := p.store.(memory.LeaseFencer); ok {
		return fencer.FailExtractionJobFenced(ctx, job.JobID, job.IngestID, job.LeaseOwner, reason)
	}
	return p.store.FailExtractionJob(ctx, job.JobID, job.IngestID, reason)
}

// ProcessAvailable drains claimable jobs with up to concurrency workers.
// Each worker keeps calling ProcessNext until the queue is idle so a single
// slow extract cannot park the other slots. concurrency<=1 stays serial.
func (p *Processor) ProcessAvailable(ctx context.Context, concurrency int) (int, error) {
	if concurrency <= 1 {
		ok, err := p.ProcessNext(ctx)
		if ok {
			return 1, err
		}
		return 0, err
	}

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		processed int
		firstErr  error
	)
	worker := func() {
		defer wg.Done()
		idleTries := 0
		for {
			if ctx.Err() != nil {
				return
			}
			ok, err := p.ProcessNext(ctx)
			if err != nil {
				mu.Lock()
				if ok {
					processed++
				}
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				if !ok {
					return
				}
				// Job already failed/requeued inside ProcessNext. Keep this
				// slot on the queue so one provider flake cannot shrink the pool.
				idleTries = 0
				continue
			}
			if ok {
				mu.Lock()
				processed++
				mu.Unlock()
				idleTries = 0
				continue
			}
			idleTries++
			if idleTries >= 5 {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	wg.Add(concurrency)
	for i := 0; i < concurrency; i++ {
		go worker()
	}
	wg.Wait()
	return processed, firstErr
}

type embeddingWriter interface {
	UpsertEmbedding(ctx context.Context, memoryID, tenantID, subjectID string, values []float32) error
}

func (p *Processor) persistEmbedding(ctx context.Context, record memory.MemoryRecord) error {
	embedder := p.embedder
	if embedder == nil {
		embedder = embedding.Default()
	}
	values, err := embedder.Embed(ctx, record.Content)
	if err != nil {
		return err
	}
	return p.persistEmbeddingValues(ctx, record, values)
}

func (p *Processor) persistEmbeddingValues(ctx context.Context, record memory.MemoryRecord, values []float32) error {
	if len(values) == 0 {
		return nil
	}
	embedder := p.embedder
	if embedder == nil {
		embedder = embedding.Default()
	}
	rec := embedding.RecordFromEmbedder(embedder, record.MemoryID, record.TenantID, record.SubjectID, values)
	if writer, ok := p.store.(interface {
		WriteEmbedding(context.Context, embedding.Record) error
	}); ok {
		return writer.WriteEmbedding(ctx, rec)
	}
	if writer, ok := p.store.(embeddingWriter); ok {
		return writer.UpsertEmbedding(ctx, record.MemoryID, record.TenantID, record.SubjectID, values)
	}
	return nil
}

func (p *Processor) PersistRuntime(ctx context.Context) {
	p.persistRuntime(ctx)
}

func (p *Processor) persistRuntime(ctx context.Context) {
	sink, ok := p.store.(interface {
		UpsertProviderRuntime(context.Context, string, []byte) error
	})
	if !ok {
		return
	}
	embedID := embedding.IdentityOf(p.embedder)
	embedStats := embedding.StatsOf(p.embedder)
	extractID := memory.ExtractorIdentityOf(p.extractor)
	extractStats := memory.ExtractorStatsOf(p.extractor)
	payload, err := json.Marshal(map[string]any{
		"embedder":            embedID,
		"embedder_stats":      embedStats,
		"embedder_signature":  embedID.Signature(),
		"embedder_fallbacks":  embedStats.Fallbacks,
		"extractor":           extractID,
		"extractor_stats":     extractStats,
		"extractor_signature": extractID.Signature(),
		"extractor_fallbacks": extractStats.Fallbacks,
	})
	if err != nil {
		return
	}
	_ = sink.UpsertProviderRuntime(ctx, "worker", payload)
}

func (p *Processor) persistEntityLinks(ctx context.Context, record memory.MemoryRecord) {
	if linker, ok := p.store.(memory.EntityLinker); ok {
		ents := memory.ExtractEntities(record.Content + " " + record.SourceText)
		if record.Metadata != nil {
			if raw, ok := record.Metadata["entities"]; ok {
				if list, ok := raw.([]string); ok && len(list) > 0 {
					ents = list
				}
			}
		}
		if len(ents) > 0 {
			_ = linker.LinkMemoryEntities(ctx, record.TenantID, record.SubjectID, record.MemoryID, ents)
		}
	}
	memory.PersistCanonicalEntity(ctx, p.store, record)

	// Mirror Service.persistEntityLinks: typed extract must land on atoms for
	// async LoCoMo/LME (default eval path), not only sync /ingest.
	if indexer, ok := p.store.(memory.AtomIndexer); ok {
		pred, _ := record.Explain["predicate"].(string)
		val, _ := record.Explain["value_norm"].(string)
		if pred == "" && record.Metadata != nil {
			if v, ok := record.Metadata["predicate"].(string); ok {
				pred = v
			}
			if v, ok := record.Metadata["value_norm"].(string); ok {
				val = v
			}
		}
		if pred != "" && val != "" {
			_ = indexer.UpsertMemoryAtom(ctx, record.TenantID, record.SubjectID, pred, val, record.MemoryID, record.ObservedAt)
		}
	}
	if rel, ok := memory.ProjectMemoryRelation(record); ok {
		if indexer, ok := p.store.(memory.RelationIndexer); ok {
			_ = indexer.UpsertMemoryRelation(ctx, rel)
		}
	}
}

func (p *Processor) persistEvidenceAndEvents(ctx context.Context, record memory.MemoryRecord) {
	if _, hasRaw := p.store.(memory.RawEvidenceWriter); !hasRaw {
		if writer, ok := p.store.(memory.EvidenceWriter); ok {
			srcType := "conversation"
			session := ""
			if record.Metadata != nil {
				if v, ok := record.Metadata["source_type"].(string); ok && v != "" {
					srcType = v
				}
				if v, ok := record.Metadata["session_id"].(string); ok {
					session = v
				}
			}
			_ = writer.ShadowWriteEvidence(ctx, record.TenantID, record.SubjectID, srcType, record.MemoryID, session, record.Content, record.MemoryID, record.ObservedAt, record.Metadata)
		}
	}
	if writer, ok := p.store.(memory.EventWriter); ok && record.Metadata != nil {
		pred, _ := record.Metadata["predicate"].(string)
		val, _ := record.Metadata["value_norm"].(string)
		if pred == "" {
			return
		}
		// Stateful current_state projection happens after supersede in
		// ProcessNext (guarded). Events still append here.
		if memory.IsStatefulPredicate(pred) && val != "" {
			return
		}
		if memory.PredicatePolicy(pred) == memory.PolicyAppendOnlyEvent || pred == memory.PredicateEvent || pred == memory.PredicateActivity {
			sum := sha256.Sum256([]byte(record.TenantID + pred + val + record.MemoryID))
			eventID := "evt_" + hex.EncodeToString(sum[:12])
			evidenceID := ""
			if record.Metadata != nil {
				if v, ok := record.Metadata["evidence_id"].(string); ok {
					evidenceID = v
				}
			}
			_ = writer.UpsertMemoryEvent(ctx, record.TenantID, record.SubjectID, eventID, pred, val, record.Content, record.MemoryID, evidenceID, record.ObservedAt, record.Confidence, memory.ExtractEntities(record.Content))
		}
	}
}
