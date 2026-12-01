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
	// ProviderSearchCacheMaxRows borne les lignes : au-delà, les plus proches de l'expiration partent.
	ProviderSearchCacheMaxRows = 200
	// ProviderSearchCacheMaxItemsBytes borne items_json d'une ligne : une page de 100 releases avec leurs fichiers
	// pèse quelques centaines de Kio, 2 Mio laissent de la marge sans laisser une réponse hostile remplir la base.
	ProviderSearchCacheMaxItemsBytes = 2 << 20
)

// ErrProviderSearchCacheTooLarge : la réponse dépasse ProviderSearchCacheMaxItemsBytes ; rien n'est écrit, l'appelant l'ignore.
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

// PutProviderSearchCache remplace la ligne queryKey, expirant ProviderSearchCacheTTL après now. Dans la même
// transaction : purge des lignes expirées à now et plafond de ProviderSearchCacheMaxRows lignes (les plus fraîches restent).
func (openedStore *Store) PutProviderSearchCache(ctx context.Context, queryKey string, items []byte, now time.Time) error {
	if len(items) > ProviderSearchCacheMaxItemsBytes {
		return ErrProviderSearchCacheTooLarge
	}
	err := openedStore.inTransaction(ctx, func(transaction *sql.Tx) error {
		if _, err := transaction.ExecContext(ctx, `DELETE FROM provider_search_cache WHERE expires_at <= ?`, now.UnixNano()); err != nil {
			return err
		}
		if _, err := transaction.ExecContext(ctx,
			`INSERT OR REPLACE INTO provider_search_cache (query_key, items_json, expires_at) VALUES (?, ?, ?)`,
			queryKey, string(items), now.Add(ProviderSearchCacheTTL).UnixNano()); err != nil {
			return err
		}
		_, err := transaction.ExecContext(ctx, `DELETE FROM provider_search_cache WHERE query_key NOT IN
(SELECT query_key FROM provider_search_cache ORDER BY expires_at DESC, query_key LIMIT ?)`, ProviderSearchCacheMaxRows)
		return err
	})
	if err != nil {
		return fmt.Errorf("put provider search cache: %w", err)
	}
	return nil
}
