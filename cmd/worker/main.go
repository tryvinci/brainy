package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"brainy/internal/config"
	"brainy/internal/embedding"
	"brainy/internal/jobs"
	"brainy/internal/memory"
	"brainy/internal/observability"
	"brainy/internal/store/postgres"
)

func main() {
	cfg := config.Load()
	logger := observability.NewLogger()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	store, err := postgres.New(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("failed to create store", "error", err)
		os.Exit(1)
	}
	defer store.Close()

	if err := store.ApplyMigrations(ctx); err != nil {
		// Match API: do not exit on migration lock/timeout — retry then continue.
		logger.Error("failed to apply migrations at boot; retrying then continuing", "error", err)
		for attempt := 1; attempt <= 5; attempt++ {
			migCtx, migCancel := context.WithTimeout(context.Background(), 3*time.Minute)
			err := store.ApplyMigrations(migCtx)
			migCancel()
			if err == nil {
				logger.Info("background migrations applied", "attempt", attempt)
				break
			}
			logger.Error("migration retry failed", "attempt", attempt, "error", err)
			time.Sleep(10 * time.Second)
		}
	}
	// Do NOT build the FTS GIN index in the worker process — CREATE INDEX
	// CONCURRENTLY on a large staging table OOMs the starter plan and Render
	// SIGTERMs the loop (~60s). API may ensure the index in the background.

	if err := config.RequireStrictProviders(cfg); err != nil {
		logger.Error("strict provider precondition failed", "error", err)
		os.Exit(1)
	}
	metrics := observability.NewMetrics()
	if cfg.RequireANN {
		if err := store.RequireANN(context.Background()); err != nil {
			logger.Error("embedding ANN precondition failed", "error", err)
			os.Exit(1)
		}
	}
	embedder := config.BuildEmbedder(cfg, logger)
	extractor := buildWorkerExtractor(cfg, logger, store, embedder)
	processor := jobs.NewProcessorWithExtractor(store, metrics, extractor).WithEmbedder(embedder)
	processor.PersistRuntime(context.Background())
	switch cfg.WorkerMode {
	case "loop":
		runLoop(processor, cfg.WorkerPollInterval, cfg.WorkerConcurrency, logger)
	default:
		processed, err := processor.ProcessNext(context.Background())
		if err != nil {
			logger.Error("processing failed", "error", err)
			os.Exit(1)
		}
		if !processed {
			logger.Info("brainy worker booted", "mode", cfg.Environment, "database", cfg.DatabaseURL, "pending_jobs", 0)
			return
		}
		logger.Info("brainy worker processed one pending extraction job")
	}
}

func buildWorkerExtractor(cfg config.Config, logger *slog.Logger, store *postgres.Store, embedder embedding.Embedder) memory.Extractor {
	providerCfg := memory.ProviderConfig{
		BaseURL: cfg.ProviderBaseURL,
		APIKey:  cfg.ProviderAPIKey,
		Model:   cfg.ProviderModel,
		Timeout: cfg.ProviderTimeout,
		Strict:  cfg.ExtractionStrict,
	}
	if !providerCfg.Configured() {
		logger.Info("worker using deterministic extractor")
		return memory.NewContextualExtractor(memory.NewDeterministicExtractor(), store).WithEmbedder(embedder)
	}
	logger.Info("worker using provider extractor", "base_url", providerCfg.BaseURL, "model", providerCfg.Model, "strict", providerCfg.Strict)
	inner := memory.NewProviderExtractor(providerCfg, nil)
	return memory.NewContextualExtractor(inner, store).WithEmbedder(embedder)
}

func runLoop(processor *jobs.Processor, interval time.Duration, concurrency int, logger *slog.Logger) {
	if concurrency <= 0 {
		concurrency = 1
	}
	logger.Info("brainy worker entering loop mode", "poll_interval", interval.String(), "concurrency", concurrency)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Run persistent worker goroutines so idle slots never collapse concurrency
	// to 1 while another subject drains a long FIFO queue.
	var wg sync.WaitGroup
	wg.Add(concurrency)
	for slot := 0; slot < concurrency; slot++ {
		go func(slotID int) {
			defer wg.Done()
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				if ctx.Err() != nil {
					return
				}
				processed, err := processor.ProcessNext(ctx)
				if err != nil {
					logger.Error("processing failed", "slot", slotID, "error", err, "processed", processed)
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
					continue
				}
				if processed {
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}(slot)
	}
	wg.Wait()
	logger.Info("brainy worker shutting down")
}
