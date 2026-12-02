package store_test

import (
	"context"
	"slices"
	"sort"
	"testing"

	"smartcampaign/internal/store"
	"smartcampaign/internal/testdb"
)

func TestLoadCatalog_ReflectsTheSeed(t *testing.T) {
	pool := testdb.New(t)
	if err := store.SeedAll(context.Background(), pool, seedDataset()); err != nil {
		t.Fatal(err)
	}
	cat, err := store.LoadCatalog(context.Background(), pool)
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	if len(cat.Cities) != 15 || !slices.Contains(cat.Cities, "Istanbul") || slices.Contains(cat.Cities, "İstanbul") {
		t.Errorf("cities = %v", cat.Cities)
	}
	if len(cat.Languages) == 0 || !slices.Contains(cat.Languages, "tr") {
		t.Errorf("languages = %v", cat.Languages)
	}
	if len(cat.Categories) == 0 {
		t.Errorf("categories empty")
	}
	for name, l := range map[string][]string{"cities": cat.Cities, "languages": cat.Languages, "categories": cat.Categories} {
		if !sort.StringsAreSorted(l) {
			t.Errorf("%s not sorted: %v", name, l)
		}
	}
}

func TestLoadCatalog_EmptyDatabaseGivesEmptyCatalog(t *testing.T) {
	pool := testdb.New(t)
	cat, err := store.LoadCatalog(context.Background(), pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Cities)+len(cat.Languages)+len(cat.Categories) != 0 {
		t.Errorf("catalog on an empty database = %+v", cat)
	}
}
