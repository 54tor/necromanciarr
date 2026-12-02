package doctor

import (
	"context"
	"slices"
	"testing"

	"necromanciarr/internal/config"
	"necromanciarr/internal/libraryprovider"
)

// sampleSearcher connaît les tailles knownSizes ; les deux premières requêtes sont celles du contrôle du filtre size.
func sampleSearcher(knownSizes []int64, sampleQueries *[]libraryprovider.Query) Searcher {
	return fakeSearcher{search: func(query libraryprovider.Query) ([]libraryprovider.Release, error) {
		if len(query.Sizes) == 0 || slices.Equal(query.Sizes, []int64{probeSizeFilter}) {
			return []libraryprovider.Release{{Infohash: "probe", Files: []libraryprovider.ReleaseFile{{Path: "probe", Size: probeSizeFilter}}}}, nil
		}
		*sampleQueries = append(*sampleQueries, query)
		var releases []libraryprovider.Release
		for _, size := range knownSizes {
			if slices.Contains(query.Sizes, size) {
				releases = append(releases, libraryprovider.Release{Infohash: "known", Files: []libraryprovider.ReleaseFile{{Path: "film.mkv", Size: size}}})
			}
		}
		return releases, nil
	}}
}

func sampleDeps(searcher Searcher, inventorySizes []int64) Deps {
	deps := depsWithSearcher(searcher)
	deps.InventorySizes = func(context.Context) ([]int64, error) { return inventorySizes, nil }
	return deps.withDefaults()
}

func TestChecks_libraryApiCountsInventorySizesKnownToTheProvider(t *testing.T) {
	var sampleQueries []libraryprovider.Query
	deps := sampleDeps(sampleSearcher([]int64{700, 900}, &sampleQueries), []int64{700, 800, 800, 900, 0})

	valeurObtenue := checkLibraryAPI(context.Background(), config.Config{LibraryAPI: "http://example.com"}, deps)

	requeteAttendue := []int64{700, 800, 900}
	if len(sampleQueries) != 1 || !slices.Equal(sampleQueries[0].Sizes, requeteAttendue) {
		t.Fatalf("valeurObtenue queries %+v, valeurAttendue one query with sizes %v", sampleQueries, requeteAttendue)
	}
	detailAttendu := message("doctor.api.sample.known", "known", "2", "sampled", "3")
	if valeurObtenue.Status != OK || len(valeurObtenue.Details) != 2 || valeurObtenue.Details[1].Params["known"] != detailAttendu.Params["known"] ||
		valeurObtenue.Details[1].Params["sampled"] != detailAttendu.Params["sampled"] || valeurObtenue.Details[1].Key != detailAttendu.Key {
		t.Fatalf("valeurObtenue %+v, valeurAttendue OK with detail %+v", valeurObtenue, detailAttendu)
	}
}

func TestChecks_libraryApiWarnsWhenTheProviderKnowsNoSampledSize(t *testing.T) {
	var sampleQueries []libraryprovider.Query
	deps := sampleDeps(sampleSearcher(nil, &sampleQueries), []int64{700, 800})

	valeurObtenue := checkLibraryAPI(context.Background(), config.Config{LibraryAPI: "http://example.com"}, deps)

	if valeurObtenue.Status != Warn || valeurObtenue.Code != CodeInventorySampleUnknown || len(valeurObtenue.Hints) != 1 {
		t.Fatalf("valeurObtenue %+v, valeurAttendue a warning %s with a hint", valeurObtenue, CodeInventorySampleUnknown)
	}
}

func TestChecks_libraryApiSendsNoSampleQueryOnAnEmptyInventory(t *testing.T) {
	var sampleQueries []libraryprovider.Query
	deps := sampleDeps(sampleSearcher(nil, &sampleQueries), nil)

	valeurObtenue := checkLibraryAPI(context.Background(), config.Config{LibraryAPI: "http://example.com"}, deps)

	if valeurObtenue.Status != OK || len(sampleQueries) != 0 {
		t.Fatalf("valeurObtenue %+v and %d sample queries, valeurAttendue OK and none", valeurObtenue, len(sampleQueries))
	}
}

func TestSampleSizes_spreadsTheSampleOverTheWholeInventory(t *testing.T) {
	inventorySizes := make([]int64, 200)
	for sizeIndex := range inventorySizes {
		inventorySizes[sizeIndex] = int64(sizeIndex + 1)
	}

	valeurObtenue := sampleSizes(inventorySizes, 4)

	valeurAttendue := []int64{1, 51, 101, 151}
	if !slices.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
}
