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
}

type freshSearchKey struct{}

// WithFreshSearch fait ignorer à Match les réponses en cache du fournisseur ; les nouvelles réponses sont réécrites.
func WithFreshSearch(ctx context.Context) context.Context {
	return context.WithValue(ctx, freshSearchKey{}, true)
}

func isFreshSearch(ctx context.Context) bool {
	fresh, _ := ctx.Value(freshSearchKey{}).(bool)
	return fresh
}

// ProviderIdentityOf rend l'empreinte SHA-256 (hexadécimale) de l'URL du fournisseur, pour Deps.ProviderIdentity.
func ProviderIdentityOf(libraryAPI string) string {
	digest := sha256.Sum256([]byte(libraryAPI))
	return hex.EncodeToString(digest[:])
}

// providerSearchKey est l'encodage canonique hors clé : l'URL n'y entre que par son empreinte.
type providerSearchKey struct {
	Provider string  `json:"provider"`
	TMDBID   int     `json:"tmdb"`
	TVDBID   int     `json:"tvdb"`
	Sizes    []int64 `json:"sizes"`
}

// searchCacheKey rend l'empreinte de la requête ; groupQuery a déjà trié et dédoublonné les tailles.
func searchCacheKey(providerIdentity string, query libraryprovider.Query) string {
	encoded, _ := json.Marshal(providerSearchKey{
		Provider: providerIdentity, TMDBID: query.TMDBID, TVDBID: query.TVDBID, Sizes: query.Sizes,
	})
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
	if cache == nil || isFreshSearch(ctx) {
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

// storeSearch garde une réponse réussie ; un échec d'écriture est ignoré et ne change pas le résultat de l'étape.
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
	if errors.Is(err, store.ErrProviderSearchCacheTooLarge) {
		slog.DebugContext(ctx, "provider search answer too large to cache", "bytes", len(items))
	}
}
