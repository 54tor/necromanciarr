package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"necromanciarr/internal/fsys"
	"necromanciarr/internal/medianame"
	"necromanciarr/internal/progress"
	"necromanciarr/internal/store"
)

// Raisons comptées par l'étape Scan.
const (
	ReasonMissingFileRemoved     = "missing_file_removed"
	ReasonChangedFileInvalidated = "changed_file_invalidated"
	ReasonEmptyRootNotPruned     = "empty_root_not_pruned"
)

type externalIDs struct {
	tmdbID, tvdbID int
}

func (ids externalIDs) String() string {
	if ids.tmdbID != 0 {
		return fmt.Sprintf("tmdb %d", ids.tmdbID)
	}
	return fmt.Sprintf("tvdb %d", ids.tvdbID)
}

// runScan inventorie les racines (une racine distante injoignable est laissée telle quelle, remote_unavailable), invalide tout candidat d'un fichier changé ou disparu, puis reporte les
// identifiants TMDB/TVDB de Radarr et Sonarr sur les fichiers de même chemin.
func runScan(ctx context.Context, deps Deps) (Result, error) {
	var result Result
	before, err := deps.Store.ListMediaFiles(ctx)
	if err != nil {
		return result, err
	}
	for rootIndex, root := range deps.LibraryRoots {
		reportProgress(ctx, &result, rootIndex, len(deps.LibraryRoots), filepath.Base(root))
		err := deps.ScanRoot(ctx, root)
		if isRemoteUnavailable(err) {
			result.count(ReasonRemoteUnavailable, 1)
			continue
		}
		if err != nil {
			return result, fmt.Errorf("scan library root %d: %w", rootIndex, err)
		}
	}
	current, err := refreshInventory(ctx, deps, &result, before)
	if err != nil {
		return result, err
	}
	return result, fillMetadataFromNames(ctx, deps, &result, current)
}

// refreshInventory invalide tout candidat d'un fichier changé depuis le dernier inventaire, retire les fichiers
// disparus et renvoie l'inventaire à jour.
func refreshInventory(ctx context.Context, deps Deps, result *Result, before []store.MediaFile) ([]store.MediaFile, error) {
	after, err := deps.Store.ListMediaFiles(ctx)
	if err != nil {
		return nil, err
	}
	if err := invalidateChangedFiles(ctx, deps, result, before, after); err != nil {
		return nil, err
	}
	removedIDs, err := removeVanishedFiles(ctx, deps, result, after)
	if err != nil {
		return nil, err
	}
	var current []store.MediaFile
	for _, file := range after {
		if !removedIDs[file.ID] {
			current = append(current, file)
		}
	}
	return current, nil
}

func invalidateChangedFiles(ctx context.Context, deps Deps, result *Result, before, after []store.MediaFile) error {
	previousByPath := map[string]store.MediaFile{}
	for _, file := range before {
		previousByPath[file.Path] = file
	}
	for _, file := range after {
		previous, known := previousByPath[file.Path]
		changed := known && (previous.Size != file.Size || !previous.ModTime.Equal(file.ModTime))
		if !changed {
			continue
		}
		invalidated, err := deps.Store.InvalidateCandidatesForFile(ctx, file.ID, deps.now())
		if err != nil {
			return err
		}
		result.count(ReasonChangedFileInvalidated, invalidated)
	}
	return nil
}

// removeVanishedFiles retire les fichiers absents du disque, racine par racine ; une racine dont tous les fichiers
// semblent absents (montage décroché, dossier vide) n'est pas élaguée.
func removeVanishedFiles(ctx context.Context, deps Deps, result *Result, files []store.MediaFile) (map[int64]bool, error) {
	removedIDs := map[int64]bool{}
	for _, root := range deps.LibraryRoots {
		underRoot := filesUnder(files, root)
		vanished := vanishedFiles(ctx, readRegistryOrLocal(deps.Registry), underRoot)
		if len(vanished) == 0 {
			continue
		}
		if len(vanished) == len(underRoot) {
			result.count(ReasonEmptyRootNotPruned, 1)
			continue
		}
		for _, file := range vanished {
			if err := deps.Store.DeleteMediaFile(ctx, file.ID, deps.now()); err != nil {
				return nil, err
			}
			removedIDs[file.ID] = true
			result.count(ReasonMissingFileRemoved, 1)
		}
	}
	return removedIDs, nil
}

func filesUnder(files []store.MediaFile, root string) []store.MediaFile {
	prefix := rootPrefix(root)
	var underRoot []store.MediaFile
	for _, file := range files {
		if strings.HasPrefix(file.Path, prefix) {
			underRoot = append(underRoot, file)
		}
	}
	return underRoot
}

// rootPrefix est le préfixe des chemins inventoriés sous root : « /racine/ » en local, « sftp://fournisseur/racine/ » à distance.
func rootPrefix(root string) string {
	location, err := fsys.ParseLocation(root)
	if err != nil || location.Volume == "" {
		return strings.TrimSuffix(filepath.Clean(root), string(filepath.Separator)) + string(filepath.Separator)
	}
	return strings.TrimSuffix(location.String(), "/") + "/"
}

// vanishedFiles ne retient que les fichiers dont l'absence est certaine ; toute autre erreur de lecture les garde.
func vanishedFiles(ctx context.Context, registry *fsys.Registry, files []store.MediaFile) []store.MediaFile {
	var vanished []store.MediaFile
	for fileIndex, file := range files {
		progress.Report(ctx, progress.Snapshot{Done: fileIndex, Total: len(files), Current: filepath.Base(file.Path)})
		if isCertainlyAbsent(registry, file.Path) {
			vanished = append(vanished, file)
		}
	}
	return vanished
}

func isCertainlyAbsent(registry *fsys.Registry, storedPath string) bool {
	location, err := locationOfStoredPath(storedPath)
	if err != nil {
		return false
	}
	readFS, path, err := registry.Read(location)
	if err != nil {
		return false
	}
	_, err = readFS.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// fillMetadataFromNames remplit titre, année, saison et épisode depuis le nom du fichier ; les identifiants connus sont conservés.
func fillMetadataFromNames(ctx context.Context, deps Deps, result *Result, files []store.MediaFile) error {
	for fileIndex, file := range files {
		reportProgress(ctx, result, fileIndex, len(files), filepath.Base(file.Path))
		parsed := medianame.Parse(file.Path)
		metadata := metadataOf(file)
		metadata.Title, metadata.Year, metadata.Season, metadata.Episode = parsed.Title, parsed.Year, parsed.Season, parsed.Episode
		if metadata != metadataOf(file) {
			if err := deps.Store.SetMediaFileMetadata(ctx, file.ID, metadata); err != nil {
				return err
			}
		}
		result.Processed++
	}
	reportProgress(ctx, result, len(files), len(files), "")
	return nil
}

func metadataOf(file store.MediaFile) store.MediaMetadata {
	return store.MediaMetadata{
		TMDBID: file.TMDBID, TVDBID: file.TVDBID, IMDBID: file.IMDBID, Title: file.Title,
		Year: file.Year, Season: file.Season, Episode: file.Episode,
	}
}
