// Command seed migrates the database and loads the deterministic fake dataset.
package main

import (
	"context"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/config"
	"smartcampaign/internal/seeddata"
	"smartcampaign/internal/store"
	"smartcampaign/migrations"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("seed: %v", err)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		return err
	}
	ds := seeddata.Generate(seeddata.Config{Users: cfg.SeedUsers, Seed: cfg.SeedRNG, Now: time.Now().UTC()})
	if cfg.SeedForce {
		if err := store.SeedAll(ctx, pool, ds); err != nil {
			return err
		}
	} else {
		seeded, err := store.SeedIfEmpty(ctx, pool, ds)
		if err != nil {
			return err
		}
		if !seeded {
			log.Printf("database already seeded; leaving data untouched (set SEED_FORCE=1 to wipe and reload)")
			return nil
		}
	}
	log.Printf("seeded %d users, %d consents, %d orders, %d cart events",
		len(ds.Users), len(ds.Consents), len(ds.Orders), len(ds.CartEvents))
	return nil
}
