package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"necromanciarr/internal/config"
	"necromanciarr/internal/doctor"
	"necromanciarr/internal/torznab"
)

const candidateAPIKey = "candidate-key-123"

func serviceCountingClientBuilds() (Service, *int) {
	calls := 0
	deps := doctor.Deps{NewTorrentClient: func(config.TorrentClient) (doctor.TorrentClient, error) {
		calls++
		return fixedTorrentClient{}, nil
	}}
	return New(Deps{DoctorDeps: deps}), &calls
}

func TestTestCandidate_badURLIsUsageErrorWithoutNetwork(t *testing.T) {
	service, calls := serviceCountingClientBuilds()
	candidates := []SetupCandidate{
		{Kind: "qbittorrent", URL: "ftp://example.com", Password: candidateAPIKey},
		{Kind: "qbittorrent", URL: "example.com:8080", Password: candidateAPIKey},
		{Kind: "qbittorrent", URL: "", Username: "alice"},
	}
	for _, candidate := range candidates {
		_, err := service.TestCandidate(context.Background(), candidate)
		if !errors.Is(err, config.ErrUsage) || strings.Contains(err.Error(), candidateAPIKey) {
			t.Fatalf("candidate %+v: valeurObtenue %v, valeurAttendue a usage error without the key", candidate, err)
		}
	}
	if *calls != 0 {
		t.Fatalf("valeurObtenue %d client builds, valeurAttendue none", *calls)
	}
}

func TestTestCandidate_unknownKindIsUsageError(t *testing.T) {
	service, calls := serviceCountingClientBuilds()

	_, err := service.TestCandidate(context.Background(), SetupCandidate{Kind: "lidarr", URL: "http://example.com", APIKey: candidateAPIKey})

	if !errors.Is(err, config.ErrUsage) || *calls != 0 {
		t.Fatalf("valeurObtenue %v with %d client builds, valeurAttendue a usage error and no build", err, *calls)
	}
}

func TestSetupCandidate_refusesRadarrAndSonarr(t *testing.T) {
	service, calls := serviceCountingClientBuilds()
	for _, kind := range []string{"radarr", "sonarr"} {
		_, err := service.TestCandidate(context.Background(), SetupCandidate{Kind: kind, URL: "http://example.com:7878", APIKey: candidateAPIKey})

		if !errors.Is(err, config.ErrUsage) || strings.Contains(err.Error(), candidateAPIKey) || *calls != 0 {
			t.Fatalf("%s: valeurObtenue %v with %d client builds, valeurAttendue a usage error and no build", kind, err, *calls)
		}
	}
}

type fixedTorrentClient struct{}

func (fixedTorrentClient) Version(context.Context) (string, error) { return "5.0", nil }
func (fixedTorrentClient) CountTorrents(context.Context) (int, bool, error) {
	return 3, false, nil
}

func TestTestCandidate_qbittorrentUsesTheCredentialsOfTheCandidate(t *testing.T) {
	var seen config.TorrentClient
	deps := doctor.Deps{NewTorrentClient: func(client config.TorrentClient) (doctor.TorrentClient, error) {
		seen = client
		return fixedTorrentClient{}, nil
	}}
	service := New(Deps{DoctorDeps: deps})

	valeurObtenue, err := service.TestCandidate(context.Background(), SetupCandidate{Kind: "qbittorrent", URL: "http://example.com:8080", Username: "alice", Password: "pw"})

	isExpected := err == nil && valeurObtenue.Status == doctor.OK && seen.BaseURL == "http://example.com:8080" && seen.User == "alice" && seen.Password == "pw" && !seen.ReadOnly
	if !isExpected {
		t.Fatalf("valeurObtenue %+v %v seen %+v, valeurAttendue OK with the candidate credentials", valeurObtenue, err, seen)
	}
}

const indexerTestURL = "https://prowlarr.example.com:9696/7/api"

func serviceWithCapsReader(capsError error) (Service, *int, *config.TorznabIndexer) {
	calls := 0
	var seen config.TorznabIndexer
	deps := doctor.Deps{NewCapsReader: func(indexer config.TorznabIndexer) (doctor.CapsReader, error) {
		seen = indexer
		calls++
		return indexerCapsReader{err: capsError}, nil
	}}
	return New(Deps{DoctorDeps: deps}), &calls, &seen
}

type indexerCapsReader struct{ err error }

func (reader indexerCapsReader) Caps(context.Context) (torznab.Caps, error) {
	return torznab.Caps{Modes: map[string][]string{"search": {"q"}}}, reader.err
}

func TestTestCandidate_torznabReadsOnlyTheCapsOfTheIndexerBuiltLikeAStoredOne(t *testing.T) {
	service, calls, seen := serviceWithCapsReader(nil)

	valeurObtenue, err := service.TestCandidate(context.Background(), SetupCandidate{Kind: "torznab", Name: "alpha", URL: indexerTestURL, APIKey: candidateAPIKey})

	isExpected := err == nil && valeurObtenue.Status == doctor.OK && *calls == 1 && seen.Name == "alpha" && seen.URL == indexerTestURL+"?apikey="+candidateAPIKey
	if !isExpected {
		t.Fatalf("valeurObtenue %+v %v seen %+v, valeurAttendue OK after one caps read of the stored-form indexer", valeurObtenue, err, seen)
	}
}

func TestTestCandidate_torznabRedactsTheKeyFromTheVerdict(t *testing.T) {
	service, _, _ := serviceWithCapsReader(fmt.Errorf("get %s?apikey=%s: refused", indexerTestURL, candidateAPIKey))

	valeurObtenue, err := service.TestCandidate(context.Background(), SetupCandidate{Kind: "torznab", Name: "alpha", URL: indexerTestURL, APIKey: candidateAPIKey})

	if err != nil || valeurObtenue.Status != doctor.Fail || strings.Contains(valeurObtenue.Detail+valeurObtenue.Hint, candidateAPIKey) {
		t.Fatalf("valeurObtenue %+v %v, valeurAttendue Fail without the key", valeurObtenue, err)
	}
}

func TestTestCandidate_invalidTorznabIsUsageErrorWithoutNetwork(t *testing.T) {
	service, calls, _ := serviceWithCapsReader(nil)
	candidates := []SetupCandidate{
		{Kind: "torznab", Name: "", URL: indexerTestURL, APIKey: candidateAPIKey},
		{Kind: "torznab", Name: "Alpha", URL: indexerTestURL, APIKey: candidateAPIKey},
		{Kind: "torznab", Name: "alpha", URL: indexerTestURL, APIKey: ""},
		{Kind: "torznab", Name: "alpha", URL: indexerTestURL + "?apikey=" + candidateAPIKey, APIKey: candidateAPIKey},
		{Kind: "torznab", Name: "alpha", URL: "https://alice:pw@prowlarr.example.com/7/api", APIKey: candidateAPIKey},
	}
	for _, candidate := range candidates {
		_, err := service.TestCandidate(context.Background(), candidate)
		if !errors.Is(err, config.ErrUsage) || strings.Contains(err.Error(), candidateAPIKey) {
			t.Fatalf("candidate %+v: valeurObtenue %v, valeurAttendue a usage error without the key", candidate, err)
		}
	}
	if *calls != 0 {
		t.Fatalf("valeurObtenue %d caps reads, valeurAttendue none", *calls)
	}
}
