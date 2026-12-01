package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"necromanciarr/internal/config"
	"necromanciarr/internal/store"
)

const (
	configEditSecretKey   = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE"
	configEditClientURL   = "http://qbit.example.com:8080"
	configEditClientKey   = "fake-client-pass-0000"
	configEditOtherKey    = "fake-client-pass-1111"
	configEditDatabaseRel = "necromanciarr.db"
)

// configEditFixture est un Service d'édition sur une vraie base et le vrai chargement, sans réseau.
type configEditFixture struct {
	service Service
	store   *store.Store
	load    StoredConfigLoader
}

func withSecretKey(environment map[string]string) map[string]string {
	environment["NECROMANCIARR_SECRET_KEY"] = configEditSecretKey
	return environment
}

func newConfigEditFixture(t *testing.T, environment map[string]string, crossSeedJS string) configEditFixture {
	t.Helper()
	return newConfigEditFixtureWithDeps(t, environment, crossSeedJS, func(*Deps) {})
}

func newConfigEditFixtureWithDeps(t *testing.T, environment map[string]string, crossSeedJS string, adjustDeps func(*Deps)) configEditFixture {
	t.Helper()
	configDir := t.TempDir()
	if crossSeedJS != "" {
		crossSeedPath := filepath.Join(configDir, "config.js")
		if err := os.WriteFile(crossSeedPath, []byte(crossSeedJS), 0o600); err != nil {
			t.Fatal(err)
		}
		environment["CROSS_SEED_CONFIG"] = crossSeedPath
	}
	openedStore, err := store.Open(filepath.Join(configDir, configEditDatabaseRel))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = openedStore.Close() })
	lookup := func(name string) (string, bool) {
		value, found := environment[name]
		return value, found
	}
	load := func(reader config.StoredReader) (config.Config, error) {
		return config.LoadWith(nil, lookup, configDir, func(string) (config.StoredReader, io.Closer, error) {
			return reader, nil, nil
		})
	}
	startup, err := load(openedStore)
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{Config: startup, ConfigStore: openedStore, LoadStoredConfig: load}
	adjustDeps(&deps)
	service := New(deps)
	return configEditFixture{service: service, store: openedStore, load: load}
}

func (fixture configEditFixture) reload(t *testing.T) config.Config {
	t.Helper()
	loaded, err := fixture.load(fixture.store)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func (fixture configEditFixture) overrides(t *testing.T) []store.ConfigOverride {
	t.Helper()
	overrides, err := fixture.store.ConfigOverrides(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return overrides
}

// putSealedRow écrit une ligne scellée sous itemID sans passer par la validation de l'édition.
func (fixture configEditFixture) putSealedRow(t *testing.T, list, itemID string, element map[string]any) {
	t.Helper()
	secretKey, err := base64.RawURLEncoding.DecodeString(configEditSecretKey)
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := config.NewSecretSealer(secretKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := sealer.SealElement(list, itemID, element); err != nil {
		t.Fatal(err)
	}
	value, err := json.Marshal(element)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.store.PutConfigOverride(context.Background(), store.ConfigOverride{List: list, ItemID: itemID, Value: value}); err != nil {
		t.Fatal(err)
	}
}

func clientElement(password any) map[string]any {
	return map[string]any{"type": "qbittorrent", "url": configEditClientURL, "password": password}
}

func clientElementWithoutSecret() map[string]any {
	return map[string]any{"type": "qbittorrent", "url": configEditClientURL}
}

func upstreamClientJS() string {
	return `module.exports = { torrentClients: ["qbittorrent:http://alice:` + configEditClientKey + `@qbit.example.com:8080"] };`
}

func TestPutItem_storesSecretSealedAndNeverReturnsIt(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()

	if err := fixture.service.PutItem(ctx, "torrentClients", "", clientElement(configEditClientKey)); err != nil {
		t.Fatal(err)
	}

	overrides := fixture.overrides(t)
	if len(overrides) != 1 || strings.Contains(string(overrides[0].Value), configEditClientKey) ||
		!strings.Contains(string(overrides[0].Value), "sealed:v1:") {
		t.Fatalf("valeurObtenue %d rows %+v, valeurAttendue one sealed row", len(overrides), overrides)
	}
	valeurObtenue := fixture.reload(t).TorrentClients[0].Password
	if valeurObtenue != configEditClientKey {
		t.Fatalf("valeurObtenue %q, valeurAttendue the stored key read back by the loader", valeurObtenue)
	}
	view, err := fixture.service.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	encodedView, _ := json.Marshal(view)
	if strings.Contains(string(encodedView), configEditClientKey) || strings.Contains(string(encodedView), "sealed:v1:") {
		t.Fatalf("valeurObtenue %s, valeurAttendue a view without any secret", encodedView)
	}
	item := view.Lists["torrentClients"][0]
	if value, present := item.Element["password"]; !present || value != nil || item.Origin != string(config.OriginAdded) {
		t.Fatalf("valeurObtenue %+v, valeurAttendue an added item whose password is present and hidden", item)
	}
}

func TestPutItem_withoutSecretKeyRejectsASecret(t *testing.T) {
	fixture := newConfigEditFixture(t, map[string]string{}, "")

	err := fixture.service.PutItem(context.Background(), "torrentClients", "", clientElement(configEditClientKey))

	if !errors.Is(err, config.ErrSecretKeyMissing) || len(fixture.overrides(t)) != 0 {
		t.Fatalf("valeurObtenue %v and %d rows, valeurAttendue ErrSecretKeyMissing and nothing written", err, len(fixture.overrides(t)))
	}
}

func TestPutItem_keepsTheStoredSecretWhenTheFieldIsOmitted(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "torrentClients", "", clientElement(configEditClientKey)); err != nil {
		t.Fatal(err)
	}
	itemID := fixture.overrides(t)[0].ItemID

	for _, element := range []map[string]any{clientElementWithoutSecret(), clientElement(nil)} {
		if err := fixture.service.PutItem(ctx, "torrentClients", itemID, element); err != nil {
			t.Fatal(err)
		}

		valeurAttendue, valeurObtenue := configEditClientKey, fixture.reload(t).TorrentClients[0].Password
		if valeurObtenue != valeurAttendue {
			t.Fatalf("element %v: valeurObtenue %q, valeurAttendue the stored key kept", element, valeurObtenue)
		}
	}
}

func TestPutItem_refusesToCarryASecretToANewDestination(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "torrentClients", "", clientElement(configEditClientKey)); err != nil {
		t.Fatal(err)
	}
	itemID := fixture.overrides(t)[0].ItemID
	storedBefore := string(fixture.overrides(t)[0].Value)

	err := fixture.service.PutItem(ctx, "torrentClients", itemID, map[string]any{"type": "qbittorrent", "url": "http://other.example.com:8080"})

	if !errors.Is(err, config.ErrUsage) || string(fixture.overrides(t)[0].Value) != storedBefore {
		t.Fatalf("valeurObtenue %v, valeurAttendue a usage error and the stored item unchanged", err)
	}
}

func TestPutItem_invalidElementWritesNothing(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	cases := []struct {
		list      string
		element   map[string]any
		fieldName string
	}{
		{"torznab", map[string]any{"url": "https://indexer.example.com/api", "apiKey": "fake"}, "name"},
		{"torrentClients", map[string]any{"type": "qbittorrent", "url": "${QBIT_URL}", "password": "fake"}, "torrentClients.url"},
		{"torrentClients", map[string]any{"type": "qbittorrent", "url": "ftp://qbit.example.com", "password": "fake"}, "torrentClients"},
		{"unknownList", map[string]any{"path": "/srv/links"}, "unknownList"},
	}
	for _, testCase := range cases {
		err := fixture.service.PutItem(context.Background(), testCase.list, "", testCase.element)

		if !errors.Is(err, config.ErrUsage) || !strings.Contains(err.Error(), testCase.fieldName) {
			t.Fatalf("%s %v: valeurObtenue %v, valeurAttendue a usage error naming %q", testCase.list, testCase.element, err, testCase.fieldName)
		}
		if rowCount := len(fixture.overrides(t)); rowCount != 0 {
			t.Fatalf("%s: valeurObtenue %d rows, valeurAttendue nothing written", testCase.list, rowCount)
		}
	}
}

func TestPutItem_refusesAVariableReferenceInEveryList(t *testing.T) {
	const secretReference = "${NECROMANCIARR_SECRET_KEY}"
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	cases := []struct {
		list      string
		element   map[string]any
		fieldName string
	}{
		{"fsProviders", map[string]any{
			"type": "sftp", "name": "seedbox", "address": "seedbox.example.com:22", "user": "media",
			"password": secretReference, "knownHosts": "/home/u/.ssh/known_hosts",
		}, "fsProviders.password"},
		{"torznab", map[string]any{"name": "indexer", "url": "https://indexer.example.com/api?apikey=" + secretReference}, "torznab.url"},
		{"trackers", map[string]any{"key": "tracker-a", "announce": []any{"https://tracker-a.example.com/" + secretReference}}, "trackers.announce"},
		{"torrentClients", map[string]any{"type": "qbittorrent", "url": "http://qbit.example.com:8080", "password": secretReference}, "torrentClients.password"},
		{"linkDirs", map[string]any{"path": "/srv/" + secretReference}, "linkDirs.path"},
	}
	for _, testCase := range cases {
		err := fixture.service.PutItem(context.Background(), testCase.list, "", testCase.element)

		if !errors.Is(err, config.ErrUsage) || !strings.Contains(err.Error(), testCase.fieldName) {
			t.Fatalf("%s: valeurObtenue %v, valeurAttendue a usage error naming %q", testCase.list, err, testCase.fieldName)
		}
		if strings.Contains(err.Error(), configEditSecretKey) || len(fixture.overrides(t)) != 0 {
			t.Fatalf("%s: valeurObtenue %v, valeurAttendue no key in the error and nothing written", testCase.list, err)
		}
	}
}

func TestDeleteItem_onUpstreamElementWritesADeletedMarker(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), upstreamClientJS())

	if err := fixture.service.DeleteItem(context.Background(), "torrentClients", configEditClientURL); err != nil {
		t.Fatal(err)
	}

	overrides := fixture.overrides(t)
	if len(overrides) != 1 || !overrides[0].Deleted || overrides[0].UpstreamFingerprint == "" {
		t.Fatalf("valeurObtenue %+v, valeurAttendue one deleted marker with the upstream fingerprint", overrides)
	}
	if clientCount := len(fixture.reload(t).TorrentClients); clientCount != 0 {
		t.Fatalf("valeurObtenue %d clients, valeurAttendue the upstream element hidden", clientCount)
	}
}

func TestDeleteItem_onAddedElementRemovesTheRow(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "linkDirs", "", map[string]any{"path": "/srv/links"}); err != nil {
		t.Fatal(err)
	}

	if err := fixture.service.DeleteItem(ctx, "linkDirs", "/srv/links"); err != nil {
		t.Fatal(err)
	}

	if rowCount := len(fixture.overrides(t)); rowCount != 0 {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue the added row removed", rowCount)
	}
}

func TestUnsetItem_restoresTheUpstreamValue(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), upstreamClientJS())
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "torrentClients", configEditClientURL, clientElement(configEditOtherKey)); err != nil {
		t.Fatal(err)
	}
	if overrides := fixture.overrides(t); overrides[0].UpstreamFingerprint == "" || fixture.reload(t).TorrentClients[0].Password != configEditOtherKey {
		t.Fatalf("valeurObtenue %+v, valeurAttendue an override with the upstream fingerprint", overrides)
	}

	if err := fixture.service.UnsetItem(ctx, "torrentClients", configEditClientURL); err != nil {
		t.Fatal(err)
	}

	valeurAttendue, valeurObtenue := configEditClientKey, fixture.reload(t).TorrentClients[0].Password
	if valeurObtenue != valeurAttendue || len(fixture.overrides(t)) != 0 {
		t.Fatalf("valeurObtenue %q, valeurAttendue the cross-seed key back and no row", valeurObtenue)
	}
}

func TestPutItem_omittedSecretOfAnUpstreamElementKeepsTheUpstreamValue(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), upstreamClientJS())

	if err := fixture.service.PutItem(context.Background(), "torrentClients", configEditClientURL, clientElementWithoutSecret()); err != nil {
		t.Fatal(err)
	}

	valeurAttendue, valeurObtenue := configEditClientKey, fixture.reload(t).TorrentClients[0].Password
	if valeurObtenue != valeurAttendue || strings.Contains(string(fixture.overrides(t)[0].Value), configEditClientKey) {
		t.Fatalf("valeurObtenue %q, valeurAttendue the upstream key kept, sealed", valeurObtenue)
	}
}

func TestSetSetting_rejectsAnUnknownKey(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")

	err := fixture.service.SetSetting(context.Background(), "unknownSetting", json.RawMessage(`"x"`))

	settings, _ := fixture.store.Settings(context.Background())
	if !errors.Is(err, config.ErrUsage) || len(settings) != 0 {
		t.Fatalf("valeurObtenue %v and %d settings, valeurAttendue a usage error and nothing written", err, len(settings))
	}
}

func TestSetSetting_rejectsAVariableReference(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")

	err := fixture.service.SetSetting(context.Background(), "linkCategory", json.RawMessage(`"${CATEGORY}"`))

	if !errors.Is(err, config.ErrUsage) || !strings.Contains(err.Error(), "linkCategory") {
		t.Fatalf("valeurObtenue %v, valeurAttendue a usage error naming linkCategory", err)
	}
}

func TestSetSetting_sealsASecretSettingAndHidesIt(t *testing.T) {
	const prowlarrSecret = "fake-prowlarr-key-0000"
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()

	err := fixture.service.SetSetting(ctx, "prowlarr", json.RawMessage(`"https://prowlarr.example.com:9696?apikey=`+prowlarrSecret+`"`))
	if err != nil {
		t.Fatal(err)
	}

	settings, _ := fixture.store.Settings(ctx)
	view, err := fixture.service.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	prowlarr := view.Settings["prowlarr"]
	if strings.Contains(string(settings["prowlarr"]), prowlarrSecret) || prowlarr.Value != nil || !prowlarr.Secret || !prowlarr.Set {
		t.Fatalf("valeurObtenue %q and %+v, valeurAttendue a sealed row and a hidden, set value", settings["prowlarr"], prowlarr)
	}
	if !strings.Contains(fixture.reload(t).Prowlarr, prowlarrSecret) {
		t.Fatal("valeurObtenue a prowlarr url without the key, valeurAttendue the stored key read back")
	}
}

func TestConfigView_marksEnvironmentLockedSettings(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{"NECROMANCIARR_LISTEN": "127.0.0.1:9000"}), "")
	ctx := context.Background()
	before, err := fixture.service.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if err := fixture.service.SetSetting(ctx, "listen", json.RawMessage(`"127.0.0.1:9001"`)); err != nil {
		t.Fatal(err)
	}

	after, err := fixture.service.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	listen := after.Settings["listen"]
	if !listen.Locked || listen.Origin != "env" || listen.Value != "127.0.0.1:9000" || after.Settings["linkType"].Locked {
		t.Fatalf("valeurObtenue %+v, valeurAttendue listen locked by the environment", listen)
	}
	if before.RestartRequired || !after.RestartRequired {
		t.Fatalf("valeurObtenue restart %v then %v, valeurAttendue false then true", before.RestartRequired, after.RestartRequired)
	}
}

func TestPutItem_trackerWithASingleAnnounceStringLoadsBackSealed(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	announce := "https://tracker.example.com/announce/fake-passkey-0000"
	valeurAttendue := []string{announce}

	err := fixture.service.PutItem(context.Background(), "trackers", "tracker-a",
		map[string]any{"key": "tracker-a", "announce": announce})
	if err != nil {
		t.Fatal(err)
	}

	overrides := fixture.overrides(t)
	if len(overrides) != 1 || strings.Contains(string(overrides[0].Value), announce) {
		t.Fatalf("valeurObtenue %+v, valeurAttendue one row without the clear announce", overrides)
	}
	trackers := fixture.reload(t).Trackers
	if len(trackers) != 1 || !slices.Equal(trackers[0].Announce, valeurAttendue) {
		t.Fatalf("valeurObtenue %+v, valeurAttendue one tracker announcing %q", trackers, valeurAttendue)
	}
}

func TestPutItem_refusedCandidateStaysAUsageErrorAfterTheStoredClass(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	valeurAttendue := ErrorCodeUsage

	err := fixture.service.PutItem(context.Background(), "torznab", "", map[string]any{"url": "http://example.com/api"})
	valeurObtenue, _ := Classify(err)

	if valeurObtenue != valeurAttendue || len(fixture.overrides(t)) != 0 {
		t.Fatalf("valeurObtenue %q (%v), valeurAttendue %q et rien d'écrit", valeurObtenue, err, valeurAttendue)
	}
}

func TestUnsetItem_removesTheRowOfAnUnknownList(t *testing.T) {
	fixture := newConfigEditFixture(t, map[string]string{}, "")
	ctx := context.Background()
	orphan := store.ConfigOverride{List: "retiredList", ItemID: "http://example.com", Value: []byte(`{}`)}
	if err := fixture.store.PutConfigOverride(ctx, orphan); err != nil {
		t.Fatal(err)
	}
	valeurAttendue := 0

	err := fixture.service.UnsetItem(ctx, orphan.List, orphan.ItemID)
	valeurObtenue := len(fixture.overrides(t))

	if err != nil || valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %d rows (%v), valeurAttendue %d", valeurObtenue, err, valeurAttendue)
	}
}

func TestUnsetItem_refusesAnUnknownListWithoutRow(t *testing.T) {
	fixture := newConfigEditFixture(t, map[string]string{}, "")

	err := fixture.service.UnsetItem(context.Background(), "retiredList", "http://example.com")

	if !errors.Is(err, ErrUnknownConfigKey) {
		t.Fatalf("valeurObtenue %v, valeurAttendue ErrUnknownConfigKey", err)
	}
}

func TestPutItem_refusesAnItemIDThatIsNotAnEndpoint(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	refusedIDs := []string{
		configEditClientURL + "/api/dummy-proxy-key-0000",
		"http://alice:dummy-pass-0000@qbit.example.com:8080",
		configEditClientURL + "?token=dummy-key-0000",
	}
	for _, refusedID := range refusedIDs {
		err := fixture.service.PutItem(context.Background(), "torrentClients", refusedID, clientElement(configEditClientKey))

		if !errors.Is(err, config.ErrUsage) || strings.Contains(err.Error(), "dummy") {
			t.Errorf("valeurObtenue %v, valeurAttendue un refus d'usage sans l'identifiant", err)
		}
	}
	if valeurObtenue := len(fixture.overrides(t)); valeurObtenue != 0 {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue 0", valeurObtenue)
	}
}

func TestPutItem_acceptsAnEndpointItemIDWithItsCollisionSuffix(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	valeurAttendue := 2

	for _, acceptedID := range []string{configEditClientURL, configEditClientURL + "#2"} {
		if err := fixture.service.PutItem(ctx, "torrentClients", acceptedID, clientElement(configEditClientKey)); err != nil {
			t.Fatalf("%s: %v", acceptedID, err)
		}
	}

	if valeurObtenue := len(fixture.overrides(t)); valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue %d", valeurObtenue, valeurAttendue)
	}
}

func TestPutItem_editsALegacyStoredItemID(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	legacyID := configEditClientURL + "/legacy"
	fixture.putSealedRow(t, "torrentClients", legacyID, clientElement(configEditClientKey))

	err := fixture.service.PutItem(ctx, "torrentClients", legacyID, clientElement(nil))
	if err != nil {
		t.Fatalf("valeurObtenue %v, valeurAttendue l'édition d'une ligne existante acceptée", err)
	}
}

const (
	configEditProxyKey    = "fake-proxy-key-0000"
	configEditPassword    = "fake-service-pass-0000"
	configEditIndexerKey  = "fake-indexer-key-0000"
	configEditIndexerURL  = "https://indexer.example.com/api/v1/12"
	configEditQbitURL     = "http://qbit.example.com:8080/proxy/{proxyKey}/qbit"
	configEditDestination = "re-enter the secrets when url changes"
)

func proxiedClient() map[string]any {
	return map[string]any{"type": "qbittorrent", "url": configEditQbitURL, "user": "alice", "password": configEditPassword, "proxyKey": configEditProxyKey}
}

func TestPutItem_sealsOnlyTheSecretsAndKeepsTheURLInClear(t *testing.T) {
	elements := map[string]map[string]any{
		"torrentClients": proxiedClient(),
		"torznab":        {"name": "idx", "url": configEditIndexerURL, "apiKey": configEditIndexerKey},
	}
	for list, element := range elements {
		fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
		clearURL := element["url"].(string)

		if err := fixture.service.PutItem(context.Background(), list, "", element); err != nil {
			t.Fatalf("%s: %v", list, err)
		}

		var stored map[string]any
		if err := json.Unmarshal(fixture.overrides(t)[0].Value, &stored); err != nil {
			t.Fatal(err)
		}
		if valeurObtenue := stored["url"]; valeurObtenue != clearURL {
			t.Errorf("%s: valeurObtenue url %v, valeurAttendue %q en clair", list, valeurObtenue, clearURL)
		}
		for _, secret := range []string{configEditPassword, configEditProxyKey, configEditIndexerKey} {
			if strings.Contains(string(fixture.overrides(t)[0].Value), secret) {
				t.Errorf("%s: valeurObtenue %s, valeurAttendue aucun secret en clair", list, fixture.overrides(t)[0].Value)
			}
		}
		fixture.reload(t)
	}
}

func TestPutItem_joinsTheSealedSecretsBackIntoTheLoadedServices(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "torrentClients", "", proxiedClient()); err != nil {
		t.Fatal(err)
	}
	if err := fixture.service.PutItem(ctx, "torznab", "", map[string]any{"name": "idx", "url": configEditIndexerURL, "apiKey": configEditIndexerKey}); err != nil {
		t.Fatal(err)
	}
	valeurAttendue := "http://qbit.example.com:8080/proxy/" + configEditProxyKey + "/qbit|" + configEditPassword + "|" +
		configEditIndexerURL + "?apikey=" + configEditIndexerKey

	loaded := fixture.reload(t)
	valeurObtenue := loaded.TorrentClients[0].BaseURL + "|" + loaded.TorrentClients[0].Password + "|" + loaded.Torznab[0].URL

	if valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %q, valeurAttendue %q", valeurObtenue, valeurAttendue)
	}
}

func TestPutItem_refusesASecretWrittenInTheURLWithoutQuotingIt(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	element := map[string]any{"type": "qbittorrent", "url": "http://qbit.example.com:8080/proxy/" + configEditProxyKey + "/qbit", "password": configEditPassword}

	err := fixture.service.PutItem(context.Background(), "torrentClients", "", element)

	if !errors.Is(err, config.ErrUsage) || !strings.Contains(err.Error(), "torrentClients.url") || strings.Contains(err.Error(), "example.com") ||
		strings.Contains(err.Error(), configEditProxyKey) || strings.Contains(err.Error(), "stored ") {
		t.Fatalf("valeurObtenue %v, valeurAttendue un refus d'écriture nommant torrentClients.url sans l'url", err)
	}
	if rowCount := len(fixture.overrides(t)); rowCount != 0 {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue rien d'écrit", rowCount)
	}
}

func TestConfigView_showsTheURLInClearAndHidesTheSecrets(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "torrentClients", "", proxiedClient()); err != nil {
		t.Fatal(err)
	}

	view, err := fixture.service.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	element := view.Lists["torrentClients"][0].Element
	encodedView, _ := json.Marshal(view)

	if valeurObtenue := element["url"]; valeurObtenue != configEditQbitURL {
		t.Fatalf("valeurObtenue %v, valeurAttendue %q", valeurObtenue, configEditQbitURL)
	}
	for _, field := range []string{"password", "proxyKey"} {
		if value, isPresent := element[field]; !isPresent || value != nil {
			t.Errorf("valeurObtenue %s = %v (présent %v), valeurAttendue présent et null", field, value, isPresent)
		}
	}
	if strings.Contains(string(encodedView), configEditProxyKey) || strings.Contains(string(encodedView), configEditPassword) {
		t.Fatalf("valeurObtenue %s, valeurAttendue une vue sans secret", encodedView)
	}
}

func TestPutItem_refusesOmittedSecretsWhenTheDestinationChanges(t *testing.T) {
	changedURLs := map[string]string{
		"host":   "http://other.example.com:8080/proxy/{proxyKey}/qbit",
		"port":   "http://qbit.example.com:8081/proxy/{proxyKey}/qbit",
		"path":   "http://qbit.example.com:8080/proxy/{proxyKey}/other",
		"scheme": "https://qbit.example.com:8080/proxy/{proxyKey}/qbit",
	}
	for change, changedURL := range changedURLs {
		fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
		ctx := context.Background()
		if err := fixture.service.PutItem(ctx, "torrentClients", "", proxiedClient()); err != nil {
			t.Fatal(err)
		}
		itemID := fixture.overrides(t)[0].ItemID

		err := fixture.service.PutItem(ctx, "torrentClients", itemID, map[string]any{"type": "qbittorrent", "url": changedURL, "password": nil})

		if !errors.Is(err, config.ErrUsage) || !strings.Contains(err.Error(), configEditDestination) {
			t.Errorf("%s: valeurObtenue %v, valeurAttendue le refus %q", change, err, configEditDestination)
		}
	}
}

func TestPutItem_keepsOmittedSecretsWhenOnlyTheUserChanges(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "torrentClients", "", proxiedClient()); err != nil {
		t.Fatal(err)
	}
	itemID := fixture.overrides(t)[0].ItemID
	valeurAttendue := "bob|" + configEditPassword

	err := fixture.service.PutItem(ctx, "torrentClients", itemID, map[string]any{"type": "qbittorrent", "url": configEditQbitURL, "user": "bob"})
	loaded := fixture.reload(t)
	valeurObtenue := loaded.TorrentClients[0].User + "|" + loaded.TorrentClients[0].Password

	if err != nil || valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %q (%v), valeurAttendue %q", valeurObtenue, err, valeurAttendue)
	}
}

func TestLoadStoredConfig_refusesAHandWrittenRowWithASecretInTheURL(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	row := store.ConfigOverride{List: "torrentClients", ItemID: configEditClientURL, Value: []byte(`{"type": "qbittorrent", "url": "` + configEditClientURL + `?token=` + configEditClientKey + `"}`)}
	if err := fixture.store.PutConfigOverride(context.Background(), row); err != nil {
		t.Fatal(err)
	}

	_, err := fixture.load(fixture.store)

	if !errors.Is(err, config.ErrInvalidStoredConfig) || strings.Contains(err.Error(), configEditClientKey) {
		t.Fatalf("valeurObtenue %v, valeurAttendue ErrInvalidStoredConfig sans la clé", err)
	}
}

func TestPutItem_refusesOmittedSecretsWhenOnlyTheProxyKeyChanges(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "torrentClients", "", proxiedClient()); err != nil {
		t.Fatal(err)
	}
	itemID := fixture.overrides(t)[0].ItemID
	valeurAttendue := "re-enter the secrets when proxyKey changes"

	err := fixture.service.PutItem(ctx, "torrentClients", itemID, map[string]any{"type": "qbittorrent", "url": configEditQbitURL, "proxyKey": "fake-other-proxy-key"})

	if !errors.Is(err, config.ErrUsage) || !strings.Contains(err.Error(), valeurAttendue) || strings.Contains(err.Error(), "fake-other") {
		t.Fatalf("valeurObtenue %v, valeurAttendue le refus %q sans la clé", err, valeurAttendue)
	}
}

func TestPutItem_keepsOmittedSecretsWhenTheSameProxyKeyIsRetyped(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "torrentClients", "", proxiedClient()); err != nil {
		t.Fatal(err)
	}
	itemID := fixture.overrides(t)[0].ItemID

	err := fixture.service.PutItem(ctx, "torrentClients", itemID, map[string]any{"type": "qbittorrent", "url": configEditQbitURL, "proxyKey": configEditProxyKey})

	if valeurObtenue := fixture.reload(t).TorrentClients[0].Password; err != nil || valeurObtenue != configEditPassword {
		t.Fatalf("valeurObtenue %q (%v), valeurAttendue le mot de passe gardé", valeurObtenue, err)
	}
}

func TestPutItem_removesTheProxyWhenTheURLLosesItsPlaceholder(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "torrentClients", "", proxiedClient()); err != nil {
		t.Fatal(err)
	}
	itemID := fixture.overrides(t)[0].ItemID
	plainElement := map[string]any{"type": "qbittorrent", "url": "http://qbit.example.com:8080/qbit", "password": configEditPassword}

	err := fixture.service.PutItem(ctx, "torrentClients", itemID, plainElement)

	var stored map[string]any
	if unmarshalErr := json.Unmarshal(fixture.overrides(t)[0].Value, &stored); unmarshalErr != nil {
		t.Fatal(unmarshalErr)
	}
	if _, hasProxyKey := stored["proxyKey"]; err != nil || hasProxyKey {
		t.Fatalf("valeurObtenue %v (%v), valeurAttendue une ligne sans proxyKey", stored, err)
	}
}

func TestPutItem_stillRefusesAnOmittedPasswordWhenTheProxyIsRemoved(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.service.PutItem(ctx, "torrentClients", "", proxiedClient()); err != nil {
		t.Fatal(err)
	}
	itemID := fixture.overrides(t)[0].ItemID

	err := fixture.service.PutItem(ctx, "torrentClients", itemID, map[string]any{"type": "qbittorrent", "url": "http://qbit.example.com:8080/qbit"})

	if !errors.Is(err, config.ErrUsage) || !strings.Contains(err.Error(), "re-enter the secrets when url changes") {
		t.Fatalf("valeurObtenue %v, valeurAttendue le refus de destination", err)
	}
}

func TestUnsetItem_removesTwoOldFormatRowsOneAfterTheOther(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	oldRows := []string{"http://first.example.com:8080", "http://second.example.com:8080"}
	for _, itemID := range oldRows {
		row := store.ConfigOverride{List: "torrentClients", ItemID: itemID, Value: []byte(`{"url": "sealed:v1:old-format"}`)}
		if err := fixture.store.PutConfigOverride(ctx, row); err != nil {
			t.Fatal(err)
		}
	}

	for _, itemID := range oldRows {
		if err := fixture.service.UnsetItem(ctx, "torrentClients", itemID); err != nil {
			t.Fatalf("%s: valeurObtenue %v, valeurAttendue la ligne retirée", itemID, err)
		}
	}

	if valeurObtenue := len(fixture.overrides(t)); valeurObtenue != 0 {
		t.Fatalf("valeurObtenue %d rows, valeurAttendue 0", valeurObtenue)
	}
	fixture.reload(t)
}

func TestUnsetSetting_removesTheRetiredCrossSeedRowThatBlocksLoading(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()
	if err := fixture.store.SetSetting(ctx, "crossSeed", []byte(`"sealed:v1:old-format"`)); err != nil {
		t.Fatal(err)
	}

	err := fixture.service.UnsetSetting(ctx, "crossSeed")
	if err != nil {
		t.Fatalf("valeurObtenue %v, valeurAttendue la ligne retirée", err)
	}
	valeurObtenue, err := fixture.store.Settings(ctx)
	if err != nil || len(valeurObtenue) != 0 {
		t.Fatalf("valeurObtenue %v (%v), valeurAttendue aucune ligne", valeurObtenue, err)
	}
}

func TestSetSetting_refusesTheRetiredCrossSeedKey(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")

	err := fixture.service.SetSetting(context.Background(), "crossSeed", json.RawMessage(`"http://cross-seed:2468"`))

	if !errors.Is(err, ErrUnknownConfigKey) {
		t.Fatalf("valeurObtenue %v, valeurAttendue ErrUnknownConfigKey", err)
	}
}

func TestCommitConfigRequestsReloadWhenHookSet(t *testing.T) {
	reloadRequests := 0
	fixture := newConfigEditFixtureWithDeps(t, withSecretKey(map[string]string{}), "", func(deps *Deps) {
		deps.RequestReload = func() { reloadRequests++ }
	})
	ctx := context.Background()

	if err := fixture.service.SetSetting(ctx, "listen", json.RawMessage(`"127.0.0.1:9001"`)); err != nil {
		t.Fatal(err)
	}

	view, err := fixture.service.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if reloadRequests != 1 || !view.ReloadPending || view.RestartRequired {
		t.Fatalf("valeurObtenue requests %d pending %v restart %v, valeurAttendue 1 true false", reloadRequests, view.ReloadPending, view.RestartRequired)
	}
}

func TestCommitConfigKeepsRestartRequiredWithoutHook(t *testing.T) {
	fixture := newConfigEditFixture(t, withSecretKey(map[string]string{}), "")
	ctx := context.Background()

	if err := fixture.service.SetSetting(ctx, "listen", json.RawMessage(`"127.0.0.1:9001"`)); err != nil {
		t.Fatal(err)
	}

	view, err := fixture.service.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !view.RestartRequired || view.ReloadPending {
		t.Fatalf("valeurObtenue restart %v pending %v, valeurAttendue true false", view.RestartRequired, view.ReloadPending)
	}
}

func TestCommitConfigRefusedWriteDoesNotRequestReload(t *testing.T) {
	reloadRequests := 0
	fixture := newConfigEditFixtureWithDeps(t, withSecretKey(map[string]string{}), "", func(deps *Deps) {
		deps.RequestReload = func() { reloadRequests++ }
	})
	ctx := context.Background()

	refusal := fixture.service.SetSetting(ctx, "linkType", json.RawMessage(`"not-a-link-type"`))

	view, err := fixture.service.ConfigView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if refusal == nil || reloadRequests != 0 || view.ReloadPending {
		t.Fatalf("valeurObtenue err %v requests %d pending %v, valeurAttendue an error, 0 and false", refusal, reloadRequests, view.ReloadPending)
	}
}

func TestConfigViewReportsPreviousReloadError(t *testing.T) {
	fixture := newConfigEditFixtureWithDeps(t, withSecretKey(map[string]string{}), "", func(deps *Deps) {
		deps.ReloadError = "boom"
	})

	view, err := fixture.service.ConfigView(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if view.ReloadError != "boom" {
		t.Fatalf("valeurObtenue %q, valeurAttendue %q", view.ReloadError, "boom")
	}
}
