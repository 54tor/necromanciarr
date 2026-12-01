package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

var providerCacheNow = time.Unix(1700000000, 0).UTC()

func countProviderCacheRows(t *testing.T, openedStore *Store) int {
	t.Helper()
	var rowCount int
	if err := openedStore.database.QueryRow(`SELECT count(*) FROM provider_search_cache`).Scan(&rowCount); err != nil {
		t.Fatal(err)
	}
	return rowCount
}

func TestProviderSearchCacheReturnsWhatWasStoredBeforeExpiry(t *testing.T) {
	openedStore := openTestStore(t)
	valeurAttendue := []byte(`[{"infohash":"a"}]`)
	if err := openedStore.PutProviderSearchCache(context.Background(), "k", valeurAttendue, providerCacheNow); err != nil {
		t.Fatal(err)
	}
	valeurObtenue, found, err := openedStore.GetProviderSearchCache(context.Background(), "k", providerCacheNow.Add(ProviderSearchCacheTTL-time.Second))
	if err != nil || !found || !bytes.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue %s %t %v, valeurAttendue %s", valeurObtenue, found, err, valeurAttendue)
	}
}

func TestProviderSearchCacheMissesAfterExpiry(t *testing.T) {
	openedStore := openTestStore(t)
	if err := openedStore.PutProviderSearchCache(context.Background(), "k", []byte(`[]`), providerCacheNow); err != nil {
		t.Fatal(err)
	}
	_, found, err := openedStore.GetProviderSearchCache(context.Background(), "k", providerCacheNow.Add(ProviderSearchCacheTTL))
	if err != nil || found {
		t.Fatalf("valeurObtenue found %t %v, valeurAttendue a miss at expiry", found, err)
	}
	_, found, err = openedStore.GetProviderSearchCache(context.Background(), "absent", providerCacheNow)
	if err != nil || found {
		t.Fatalf("valeurObtenue found %t %v, valeurAttendue a miss on an unknown key", found, err)
	}
}

func TestProviderSearchCacheRefusesAnAnswerLargerThanTheBound(t *testing.T) {
	openedStore := openTestStore(t)
	oversizedAnswer := bytes.Repeat([]byte("x"), ProviderSearchCacheMaxItemsBytes+1)
	err := openedStore.PutProviderSearchCache(context.Background(), "k", oversizedAnswer, providerCacheNow)
	if !errors.Is(err, ErrProviderSearchCacheTooLarge) {
		t.Fatalf("valeurObtenue %v, valeurAttendue ErrProviderSearchCacheTooLarge", err)
	}
	if rowCount := countProviderCacheRows(t, openedStore); rowCount != 0 {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue 0", rowCount)
	}
}

func TestProviderSearchCachePurgesExpiredRowsOnWrite(t *testing.T) {
	openedStore := openTestStore(t)
	if err := openedStore.PutProviderSearchCache(context.Background(), "old", []byte(`[]`), providerCacheNow); err != nil {
		t.Fatal(err)
	}
	if err := openedStore.PutProviderSearchCache(context.Background(), "new", []byte(`[]`), providerCacheNow.Add(ProviderSearchCacheTTL+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rowCount := countProviderCacheRows(t, openedStore); rowCount != 1 {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue 1", rowCount)
	}
}

func TestProviderSearchCacheKeepsRowCountUnderTheBound(t *testing.T) {
	openedStore := openTestStore(t)
	for index := 0; index < ProviderSearchCacheMaxRows+5; index++ {
		writtenAt := providerCacheNow.Add(time.Duration(index) * time.Second)
		if err := openedStore.PutProviderSearchCache(context.Background(), fmt.Sprintf("k%d", index), []byte(`[]`), writtenAt); err != nil {
			t.Fatal(err)
		}
	}
	if rowCount := countProviderCacheRows(t, openedStore); rowCount != ProviderSearchCacheMaxRows {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue %d", rowCount, ProviderSearchCacheMaxRows)
	}
	readAt := providerCacheNow.Add(time.Hour)
	if _, found, _ := openedStore.GetProviderSearchCache(context.Background(), "k0", readAt); found {
		t.Fatal("valeurObtenue the oldest row kept, valeurAttendue it evicted")
	}
	if _, found, _ := openedStore.GetProviderSearchCache(context.Background(), fmt.Sprintf("k%d", ProviderSearchCacheMaxRows+4), readAt); !found {
		t.Fatal("valeurObtenue the newest row missing, valeurAttendue it kept")
	}
}

func TestProviderSearchCacheOverwritesTheSameKey(t *testing.T) {
	openedStore := openTestStore(t)
	for _, answer := range []string{`[1]`, `[2]`} {
		if err := openedStore.PutProviderSearchCache(context.Background(), "k", []byte(answer), providerCacheNow); err != nil {
			t.Fatal(err)
		}
	}
	valeurObtenue, found, err := openedStore.GetProviderSearchCache(context.Background(), "k", providerCacheNow)
	if err != nil || !found || string(valeurObtenue) != `[2]` || countProviderCacheRows(t, openedStore) != 1 {
		t.Fatalf("valeurObtenue %s %t %v, valeurAttendue [2] in a single row", valeurObtenue, found, err)
	}
}
