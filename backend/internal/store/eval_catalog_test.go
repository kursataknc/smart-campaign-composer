package store_test

import (
	"context"
	"reflect"
	"testing"

	"smartcampaign/internal/evalrun"
	"smartcampaign/internal/segment"
	"smartcampaign/internal/store"
	"smartcampaign/internal/testdb"
)

// The evaluation prompts the model with a catalog written in a file. If the
// seed changes, the evaluation must not keep measuring against the old values.
func TestEvalCatalogMatchesSeed(t *testing.T) {
	pool := testdb.New(t)
	if err := store.SeedAll(context.Background(), pool, seedDataset()); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadCatalog(context.Background(), pool)
	if err != nil {
		t.Fatal(err)
	}
	want, _, err := evalrun.LoadCases("../../testdata/eval/briefs.json")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(segment.Catalog(got), want) {
		t.Fatalf("database catalog %+v\nbriefs.json   %+v", got, want)
	}
}
