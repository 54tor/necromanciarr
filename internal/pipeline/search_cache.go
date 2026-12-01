package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"necromanciarr/internal/libraryprovider"
	"necromanciarr/internal/store"
)

// providerSearchCache est la part du store qui garde les réponses du fournisseur ; *store.Store convient.
type providerSearchCache interface {
	GetProviderSearchCache(ctx context.Context, queryKey string, now time.Time) ([]byte, bool, error)
	PutProviderSearchCache(ctx context.Context, queryKey string, items []byte, now time.Time) error
	DeleteProviderSearchCache(ctx context.Context, queryKey string) error
}

var _ providerSearchCache = (*store.Store)(nil)

type freshSearchKey struct{}

// WithFreshSearch fait ignorer à Match les réponses en cache du fournisseur ; les nouvelles réponses sont réécrites.
func WithFreshSearch(ctx context.Context) context.Context {
	return context.WithValue(ctx, freshSearchKey{}, true)
}

// IsFreshSearch indique si ctx demande de contourner le cache de recherche.
func IsFreshSearch(ctx context.Context) bool {
	fresh, _ := ctx.Value(freshSearchKey{}).(bool)
	return fresh
}

// ProviderIdentityOf rend l'empreinte SHA-256 (hexadécimale) de l'URL et du jeton du fournisseur, pour Deps.ProviderIdentity.
func ProviderIdentityOf(libraryAPI, token string) string {
	digest := sha256.Sum256([]byte(libraryAPI + "\x00" + token))
	return hex.EncodeToString(digest[:])
}

// searchCacheKeyVersion s'incrémente quand la forme de la clé ou des réponses mises en cache change.
const searchCacheKeyVersion = 1

// providerSearchKey est l'encodage canonique de la clé : la requête entière, le fournisseur par son empreinte.
type providerSearchKey struct {
	Version  int                   `json:"version"`
	Provider string                `json:"provider"`
	Query    libraryprovider.Query `json:"query"`
}

// searchCacheKey rend l'empreinte de la requête ; groupQuery a déjà trié et dédoublonné les tailles.
func searchCacheKey(providerIdentity string, query libraryprovider.Query) string {
	encoded, _ := json.Marshal(providerSearchKey{Version: searchCacheKeyVersion, Provider: providerIdentity, Query: query})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

// searchCacheOf rend le cache utilisable, ou nil sans identité de fournisseur ou si le store n'en a pas.
func searchCacheOf(deps Deps) providerSearchCache {
	if deps.ProviderIdentity == "" {
		return nil
	}
	cache, hasCache := deps.Store.(providerSearchCache)
	if !hasCache {
		return nil
	}
	return cache
}

// lookupSearch rend la réponse en cache ; toute erreur de lecture ou de décodage vaut absence.
func lookupSearch(ctx context.Context, deps Deps, queryKey string) ([]libraryprovider.Release, bool) {
	cache := searchCacheOf(deps)
	if cache == nil || IsFreshSearch(ctx) {
		return nil, false
	}
	items, found, err := cache.GetProviderSearchCache(ctx, queryKey, deps.now())
	if err != nil || !found {
		return nil, false
	}
	var releases []libraryprovider.Release
	if err := json.Unmarshal(items, &releases); err != nil {
		return nil, false
	}
	return releases, true
}

// storeSearch garde une réponse réussie ; après un échec d'écriture, l'ancienne réponse de la clé est retirée sans
// changer le résultat de l'étape.
func storeSearch(ctx context.Context, deps Deps, queryKey string, releases []libraryprovider.Release) {
	cache := searchCacheOf(deps)
	if cache == nil || ctx.Err() != nil || lockLost(ctx) {
		return
	}
	items, err := json.Marshal(releases)
	if err != nil {
		return
	}
	err = cache.PutProviderSearchCache(ctx, queryKey, items, deps.now())
	switch {
	case err == nil:
	case errors.Is(err, store.ErrProviderSearchCacheTooLarge):
		slog.DebugContext(ctx, "provider search answer too large to cache", "bytes", len(items))
	default:
		slog.DebugContext(ctx, "provider search cache write failed", "error", err.Error())
		_ = cache.DeleteProviderSearchCache(ctx, queryKey)
	}
}
