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

func TestProviderSearchCacheTooLargeAnswerRemovesTheOldRowOfTheSameKey(t *testing.T) {
	openedStore := openTestStore(t)
	if err := openedStore.PutProviderSearchCache(context.Background(), "k", []byte(`[]`), providerCacheNow); err != nil {
		t.Fatal(err)
	}
	oversizedAnswer := bytes.Repeat([]byte("x"), ProviderSearchCacheMaxItemsBytes+1)

	err := openedStore.PutProviderSearchCache(context.Background(), "k", oversizedAnswer, providerCacheNow)

	if !errors.Is(err, ErrProviderSearchCacheTooLarge) {
		t.Fatalf("valeurObtenue %v, valeurAttendue ErrProviderSearchCacheTooLarge", err)
	}
	if valeurObtenue := countProviderCacheRows(t, openedStore); valeurObtenue != 0 {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue 0", valeurObtenue)
	}
}

func TestProviderSearchCacheDeleteRemovesOnlyThatKey(t *testing.T) {
	openedStore := openTestStore(t)
	for _, queryKey := range []string{"kept", "removed"} {
		if err := openedStore.PutProviderSearchCache(context.Background(), queryKey, []byte(`[]`), providerCacheNow); err != nil {
			t.Fatal(err)
		}
	}

	if err := openedStore.DeleteProviderSearchCache(context.Background(), "removed"); err != nil {
		t.Fatal(err)
	}

	_, keptFound, keptErr := openedStore.GetProviderSearchCache(context.Background(), "kept", providerCacheNow)
	_, removedFound, removedErr := openedStore.GetProviderSearchCache(context.Background(), "removed", providerCacheNow)
	if keptErr != nil || removedErr != nil || !keptFound || removedFound {
		t.Fatalf("valeurObtenue kept %t removed %t (%v %v), valeurAttendue kept true removed false", keptFound, removedFound, keptErr, removedErr)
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

func putProviderAnswer(t *testing.T, openedStore *Store, key string, items []byte, writtenAt time.Time, limits providerSearchCacheLimits) {
	t.Helper()
	if err := openedStore.putProviderSearchCache(context.Background(), key, items, writtenAt, limits); err != nil {
		t.Fatal(err)
	}
}

func providerAnswerIsCached(t *testing.T, openedStore *Store, key string) bool {
	t.Helper()
	_, found, err := openedStore.GetProviderSearchCache(context.Background(), key, providerCacheNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestProviderSearchCacheEvictsOldestRowsBeyondTheRowBound(t *testing.T) {
	openedStore := openTestStore(t)
	limits := providerSearchCacheLimits{maxRows: 3, maxTotalBytes: 1 << 20, checkInterval: 1, evictionBatch: 1}
	for index := 0; index < 5; index++ {
		putProviderAnswer(t, openedStore, fmt.Sprintf("k%d", index), []byte(`[]`), providerCacheNow.Add(time.Duration(index)*time.Second), limits)
	}
	if rowCount := countProviderCacheRows(t, openedStore); rowCount != 3 {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue 3", rowCount)
	}
	if providerAnswerIsCached(t, openedStore, "k0") || providerAnswerIsCached(t, openedStore, "k1") {
		t.Fatal("valeurObtenue the oldest rows kept, valeurAttendue them evicted")
	}
	if !providerAnswerIsCached(t, openedStore, "k4") {
		t.Fatal("valeurObtenue the newest row missing, valeurAttendue it kept")
	}
}

func TestProviderSearchCacheEvictsOldestRowsBeyondTheTotalBytesBound(t *testing.T) {
	openedStore := openTestStore(t)
	limits := providerSearchCacheLimits{maxRows: 100, maxTotalBytes: 25, checkInterval: 1, evictionBatch: 1}
	for index := 0; index < 4; index++ {
		putProviderAnswer(t, openedStore, fmt.Sprintf("k%d", index), bytes.Repeat([]byte("x"), 10), providerCacheNow.Add(time.Duration(index)*time.Second), limits)
	}
	if rowCount := countProviderCacheRows(t, openedStore); rowCount != 2 {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue 2", rowCount)
	}
	if providerAnswerIsCached(t, openedStore, "k1") || !providerAnswerIsCached(t, openedStore, "k3") {
		t.Fatal("valeurObtenue wrong rows kept, valeurAttendue the two newest")
	}
}

func TestProviderSearchCacheKeepsAllRowsOfALargeMatchRun(t *testing.T) {
	openedStore := openTestStore(t)
	const groupCount = 5000
	for index := 0; index < groupCount; index++ {
		writtenAt := providerCacheNow.Add(time.Duration(index) * time.Millisecond)
		if err := openedStore.PutProviderSearchCache(context.Background(), fmt.Sprintf("group-%d", index), []byte(`[]`), writtenAt); err != nil {
			t.Fatal(err)
		}
	}
	if rowCount := countProviderCacheRows(t, openedStore); rowCount != groupCount {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue %d", rowCount, groupCount)
	}
	if !providerAnswerIsCached(t, openedStore, "group-0") {
		t.Fatal("valeurObtenue the first group evicted, valeurAttendue it kept")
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
