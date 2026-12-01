package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	// ProviderSearchCacheTTL est la durée de vie d'une réponse de recherche du fournisseur de bibliothèque.
	ProviderSearchCacheTTL = 7 * 24 * time.Hour
	// ProviderSearchCacheMaxRows borne les lignes : une par groupe, donc de quoi couvrir une bibliothèque entière.
	ProviderSearchCacheMaxRows = 50_000
	// ProviderSearchCacheMaxItemsBytes borne items_json d'une ligne (une page de 100 releases pèse quelques centaines de Kio).
	ProviderSearchCacheMaxItemsBytes = 2 << 20
	// ProviderSearchCacheMaxTotalBytes borne la somme des items_json de toutes les lignes.
	ProviderSearchCacheMaxTotalBytes = 256 << 20

	providerSearchCacheEvictionBatch = 100
	providerSearchCacheCheckInterval = 100
	providerSearchCacheLargeRowBytes = 64 << 10
)

type providerSearchCacheLimits struct {
	maxRows       int
	maxTotalBytes int64
	checkInterval uint64
	evictionBatch int
}

var defaultProviderSearchCacheLimits = providerSearchCacheLimits{
	maxRows:       ProviderSearchCacheMaxRows,
	maxTotalBytes: ProviderSearchCacheMaxTotalBytes,
	checkInterval: providerSearchCacheCheckInterval,
	evictionBatch: providerSearchCacheEvictionBatch,
}

// ErrProviderSearchCacheTooLarge : la réponse dépasse ProviderSearchCacheMaxItemsBytes ; elle n'est pas écrite et l'ancienne ligne de la clé est retirée.
var ErrProviderSearchCacheTooLarge = errors.New("store: provider search cache answer is too large")

// GetProviderSearchCache rend la réponse en cache de la requête (found faux si absente ou expirée à now).
func (openedStore *Store) GetProviderSearchCache(ctx context.Context, queryKey string, now time.Time) (items []byte, found bool, err error) {
	err = openedStore.database.QueryRowContext(ctx,
		`SELECT items_json FROM provider_search_cache WHERE query_key = ? AND expires_at > ?`,
		queryKey, now.UnixNano()).Scan(&items)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("get provider search cache: %w", err)
	}
	return items, true, nil
}

// PutProviderSearchCache remplace la ligne queryKey, expirant ProviderSearchCacheTTL après now ; purge les lignes expirées et applique les plafonds.
func (openedStore *Store) PutProviderSearchCache(ctx context.Context, queryKey string, items []byte, now time.Time) error {
	return openedStore.putProviderSearchCache(ctx, queryKey, items, now, defaultProviderSearchCacheLimits)
}

// DeleteProviderSearchCache retire la réponse en cache de queryKey, pour ne pas servir une réponse dépassée.
func (openedStore *Store) DeleteProviderSearchCache(ctx context.Context, queryKey string) error {
	if _, err := openedStore.database.ExecContext(ctx, `DELETE FROM provider_search_cache WHERE query_key = ?`, queryKey); err != nil {
		return fmt.Errorf("delete provider search cache: %w", err)
	}
	return nil
}

func (openedStore *Store) putProviderSearchCache(ctx context.Context, queryKey string, items []byte, now time.Time, limits providerSearchCacheLimits) error {
	if len(items) > ProviderSearchCacheMaxItemsBytes {
		return errors.Join(ErrProviderSearchCacheTooLarge, openedStore.DeleteProviderSearchCache(ctx, queryKey))
	}
	boundsDue := openedStore.providerCachePuts.Add(1)%limits.checkInterval == 0 || len(items) > providerSearchCacheLargeRowBytes
	err := openedStore.inTransaction(ctx, func(transaction *sql.Tx) error {
		if _, err := transaction.ExecContext(ctx, `DELETE FROM provider_search_cache WHERE expires_at <= ?`, now.UnixNano()); err != nil {
			return err
		}
		if _, err := transaction.ExecContext(ctx,
			`INSERT OR REPLACE INTO provider_search_cache (query_key, items_json, items_bytes, expires_at) VALUES (?, ?, ?, ?)`,
			queryKey, items, len(items), now.Add(ProviderSearchCacheTTL).UnixNano()); err != nil {
			return err
		}
		if !boundsDue {
			return nil
		}
		return evictBeyondProviderSearchCacheBounds(ctx, transaction, limits)
	})
	if err != nil {
		return fmt.Errorf("put provider search cache: %w", err)
	}
	return nil
}

func evictBeyondProviderSearchCacheBounds(ctx context.Context, transaction *sql.Tx, limits providerSearchCacheLimits) error {
	for {
		var rowCount int
		var totalBytes int64
		if err := transaction.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(items_bytes), 0) FROM provider_search_cache`).Scan(&rowCount, &totalBytes); err != nil {
			return err
		}
		rowsOverBound := rowCount - limits.maxRows
		if rowsOverBound <= 0 && totalBytes <= limits.maxTotalBytes {
			return nil
		}
		evictedRows := limits.evictionBatch
		if rowsOverBound > 0 {
			evictedRows = rowsOverBound
		}
		if _, err := transaction.ExecContext(ctx,
			`DELETE FROM provider_search_cache WHERE rowid IN (SELECT rowid FROM provider_search_cache ORDER BY expires_at LIMIT ?)`, evictedRows); err != nil {
			return err
		}
	}
}
