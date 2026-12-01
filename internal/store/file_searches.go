package store

import (
	"context"
	"fmt"
	"time"
)

// FileSearchState est le résultat de la dernière recherche d'un fichier chez le fournisseur.
type FileSearchState string

const (
	FileSearchFound    FileSearchState = "found"
	FileSearchNotFound FileSearchState = "not_found"
)

// FileSearch garde l'état de la recherche d'un fichier ; Size sert à l'invalider quand le fichier change.
type FileSearch struct {
	MediaFileID int64
	Size        int64
	Provider    string
	State       FileSearchState
	SearchedAt  time.Time
}

// SaveFileSearch remplace l'état de recherche du fichier.
func (openedStore *Store) SaveFileSearch(ctx context.Context, search FileSearch) error {
	_, err := openedStore.database.ExecContext(ctx, `
INSERT INTO file_searches (media_file_id, size, provider, state, searched_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT(media_file_id) DO UPDATE SET size = excluded.size, provider = excluded.provider,
	state = excluded.state, searched_at = excluded.searched_at`,
		search.MediaFileID, search.Size, search.Provider, string(search.State), search.SearchedAt.UnixNano())
	if err != nil {
		return fmt.Errorf("save file search: %w", err)
	}
	return nil
}

// ListValidFileSearches rend l'état par fichier pour le fournisseur, sans les recherches dont la taille ne correspond plus au fichier.
func (openedStore *Store) ListValidFileSearches(ctx context.Context, provider string) (map[int64]FileSearchState, error) {
	rows, err := openedStore.database.QueryContext(ctx, `
SELECT file_searches.media_file_id, file_searches.state FROM file_searches
JOIN media_files ON media_files.id = file_searches.media_file_id
WHERE file_searches.provider = ? AND file_searches.size = media_files.size`, provider)
	if err != nil {
		return nil, fmt.Errorf("list file searches: %w", err)
	}
	defer func() { _ = rows.Close() }()
	statesByFile := map[int64]FileSearchState{}
	for rows.Next() {
		var mediaFileID int64
		var state FileSearchState
		if err := rows.Scan(&mediaFileID, &state); err != nil {
			return nil, fmt.Errorf("scan file search: %w", err)
		}
		statesByFile[mediaFileID] = state
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list file searches: %w", err)
	}
	return statesByFile, nil
}

// ClearFileSearches oublie toutes les recherches, pour tout rechercher de nouveau.
func (openedStore *Store) ClearFileSearches(ctx context.Context) error {
	if _, err := openedStore.database.ExecContext(ctx, `DELETE FROM file_searches`); err != nil {
		return fmt.Errorf("clear file searches: %w", err)
	}
	return nil
}
