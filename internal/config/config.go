// Package config charge la configuration : base SQLite, config.js de cross-seed, .env, variables d'environnement et
// options de ligne de commande.
package config

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"necromanciarr/internal/crossseed"
	"necromanciarr/internal/fsys"
	"necromanciarr/internal/i18n"
)

const (
	defaultListenAddr         = "127.0.0.1:8787"
	defaultDBPath             = "necromanciarr.db"
	defaultReadBytesPerSecond = 20 * 1024 * 1024
	// defaultTieBreakReadBytes (50 Gio) laisse départager plusieurs copies d'un gros média sans relire sans fin des
	// copies identiques, que le hash ne séparera jamais.
	defaultTieBreakReadBytes = 50 << 30
	redactedSecret           = "[redacted]"
	defaultDedupeMinFileAge  = 10 * time.Minute
	defaultLinkType          = "hardlink"

	envConfigDir            = "CONFIG_DIR"
	envLibraryAPI           = "LIBRARY_API"
	envAuthToken            = "NECROMANCIARR_AUTH_TOKEN"
	envListen               = "NECROMANCIARR_LISTEN"
	envLibraryProviderToken = "LIBRARY_PROVIDER_TOKEN"
	envCrossSeedMode        = "CROSS_SEED_MODE"
	envSeedTags             = "NECROMANCIARR_SEED_TAGS"
	envSeedCategory         = "NECROMANCIARR_SEED_CATEGORY"
	envLanguage             = "NECROMANCIARR_LANGUAGE"
	// envPartialMaxMissingPercent plafonne les pièces manquantes des propositions partielles (pourcentage).
	envPartialMaxMissingPercent = "NECROMANCIARR_PARTIAL_MAX_MISSING_PERCENT"
)

// PathRule traduit un préfixe de chemin entre deux vues du même stockage (hôte, conteneur, client torrent).
type PathRule struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Config est la configuration effective. Les jetons ne viennent que de l'environnement
// et sont exclus de toute sérialisation.
type Config struct {
	ConfigDir string `json:"configDir"`
	// WorkingDirDotEnv dit que le .env du dossier courant a été lu (le dossier de configuration n'en a pas).
	WorkingDirDotEnv   bool            `json:"workingDirDotEnv"`
	ListenAddr         string          `json:"listen"`
	DBPath             string          `json:"dbPath"`
	ReadBytesPerSecond int64           `json:"readBytesPerSecond"`
	TieBreakReadBytes  int64           `json:"tieBreakReadBytes"`
	VerifyMode         string          `json:"verifyMode"`
	LibraryAPI         string          `json:"libraryApi"`
	LibraryRoots       []string        `json:"libraryRoots"`
	PathRules          []PathRule      `json:"pathMappings"`
	TorrentClients     []TorrentClient `json:"torrentClients"`
	// Torznab liste les indexeurs de secours ; Prowlarr (URL de l'API native, clé comprise) ne sert qu'à doctor ;
	// SourceOrder range les sources (provider d'abord).
	Torznab     []TorznabIndexer `json:"torznab"`
	Prowlarr    string           `json:"prowlarr"`
	SourceOrder []string         `json:"sourceOrder"`
	// Trackers donne l'annonce (passkey comprise) de chaque tracker, injectée au seed ; triés par clé.
	Trackers    []Tracker    `json:"trackers"`
	Dedupe      Dedupe       `json:"dedupe"`
	FSProviders []FSProvider `json:"fsProviders"`
	// LinkDirs, LinkType, SkipRecheck et LinkCategory reprennent les réglages de liens de cross-seed.
	LinkDirs        []string         `json:"linkDirs"`
	LinkType        string           `json:"linkType"`
	SkipRecheck     bool             `json:"skipRecheck"`
	LinkCategory    string           `json:"linkCategory"`
	CrossSeed       *CrossSeedDaemon `json:"crossSeed,omitempty"`
	CrossSeedImport CrossSeedImport  `json:"crossSeedImport"`
	// CrossSeedMode : auto (défaut), delegate, native ou off ; voir crossseed.ResolveMode.
	CrossSeedMode string `json:"crossSeedMode"`
	// Origins dit d'où vient chaque réglage et chaque élément de liste ; OrphanOverrides liste les surcharges sans
	// élément amont, gardées en base mais sans effet.
	Origins         []ValueOrigin    `json:"origins"`
	OrphanOverrides []OrphanOverride `json:"orphanOverrides"`
	// UpstreamElements donne, par liste, les éléments importés de cross-seed avant surcharge : secrets en clair,
	// jamais sérialisés ni affichés.
	UpstreamElements map[string][]Element `json:"-"`
	// SeedTags sont les tags posés avec la catégorie sur chaque torrent ajouté ; la liste remplace le défaut.
	SeedTags []string `json:"seedTags"`
	// PartialMaxMissingPercent : au-delà de ce pourcentage de pièces manquantes, un torrent incomplet n'est pas proposé
	// (100 = sans plafond).
	PartialMaxMissingPercent float64 `json:"partialMaxMissingPercent"`
	// Language est la langue d'affichage (fr par défaut) ; son origine est dans Origins.
	Language i18n.Language `json:"language"`
	// PublicURL est l'origine http(s) que les utilisateurs atteignent (vide : inconnue) ; elle fixe l'origine de WebAuthn
	// et l'attribut Secure du cookie de session.
	PublicURL string `json:"publicUrl"`

	AuthToken            string `json:"-"`
	LibraryProviderToken string `json:"-"`
	// SecretKey est NECROMANCIARR_SECRET_KEY décodée (32 octets) : elle scelle les .torrent d'indexeur. Jamais
	// sérialisée ni rendue ; sa remise à zéro n'est qu'un effort, Go ne garantit pas l'absence de copie.
	SecretKey []byte `json:"-"`
	// StoredLayerSkipped dit que la base invalide a été ignorée pour la réparer par les actions config.
	StoredLayerSkipped bool `json:"-"`
}

// fileConfig est la configuration brute (réglages et formes brutes des listes) avant analyse des chaînes de service.
type fileConfig struct {
	Listen             string            `json:"listen"`
	ReadBytesPerSecond int64             `json:"readBytesPerSecond"`
	TieBreakReadBytes  int64             `json:"tieBreakReadBytes"`
	VerifyMode         string            `json:"verifyMode"`
	LibraryAPI         string            `json:"libraryApi"`
	LibraryToken       string            `json:"libraryToken"`
	LibraryRoots       []string          `json:"libraryRoots"`
	PathMappings       []PathRule        `json:"pathMappings"`
	TorrentClients     []string          `json:"torrentClients"`
	Torznab            []json.RawMessage `json:"torznab"`
	Trackers           json.RawMessage   `json:"trackers"`
	Prowlarr           string            `json:"prowlarr"`
	SourceOrder        []string          `json:"sourceOrder"`
	Dedupe             fileDedupe        `json:"dedupe"`
	FSProviders        []json.RawMessage `json:"fsProviders"`
	LinkDirs           []string          `json:"linkDirs"`
	LinkType           string            `json:"linkType"`
	SkipRecheck        *bool             `json:"skipRecheck"`
	LinkCategory       string            `json:"linkCategory"`
	CrossSeedURL       string            `json:"crossSeedUrl"`
	CrossSeedAPIKey    string            `json:"crossSeedApiKey"`
	PublicURL          string            `json:"publicUrl"`
	CrossSeedMode      string            `json:"crossSeedMode"`
	SeedTags           []string          `json:"seedTags"`
	// PartialMaxMissingPercent : nil distingue une clé absente de 0, qui est accepté.
	PartialMaxMissingPercent *float64 `json:"partialMaxMissingPercent"`
	Language                 string   `json:"language"`
}

// Dedupe règle le remplacement, côté torrent, des copies d'un fichier de la bibliothèque par des liens. TorrentRoots
// vide laisse la fonction inactive ; Kinds donne l'ordre de préférence parmi symlink, hardlink et reflink.
type Dedupe struct {
	TorrentRoots     []string      `json:"torrentRoots"`
	Kinds            []string      `json:"kinds"`
	RelativeSymlinks bool          `json:"relativeSymlinks"`
	MinFileAge       time.Duration `json:"minFileAge"`
	RecheckAfter     bool          `json:"recheckAfter"`
	// Verify : auto (défaut, empreinte du stockage si possible, sinon lecture complète), full, sampled ou hash.
	Verify string `json:"verify"`
}

// fileDedupe : les booléens sont des pointeurs pour distinguer une clé absente (défaut true) d'un false explicite.
type fileDedupe struct {
	TorrentRoots     []string `json:"torrentRoots"`
	Kinds            []string `json:"kinds"`
	RelativeSymlinks *bool    `json:"relativeSymlinks"`
	MinFileAge       string   `json:"minFileAge"`
	RecheckAfter     *bool    `json:"recheckAfter"`
	Verify           string   `json:"verify"`
}

var dedupeLinkKinds = []string{"symlink", "hardlink", "reflink"}

// Les modes de vérification reprennent ceux de pipeline.ParseVerifyMode (pipeline importe déjà config) ; un test de
// internal/app garde les deux listes alignées.
const (
	VerifyModeFull = "full"
	VerifyModeFast = "fast"
)

// VerifyModes rend les valeurs admises pour verifyMode.
func VerifyModes() []string { return []string{VerifyModeFull, VerifyModeFast} }

// commandLine regroupe les options reconnues ; set indique celles réellement passées.
type commandLine struct {
	listen, libraryAPI, configDir, dbPath string
	language                              string
	crossSeedConfig, crossSeedMode        string
	readBytesPerSecond                    int64
	verifyMode                            string
	set                                   map[string]bool
}

// ErrUsage signale une ligne de commande invalide (option inconnue, argument en trop, aide demandée).
var ErrUsage = errors.New("usage")

// ErrInvalidStoredConfig signale un contenu de base illisible ou invalide : doctor le diagnostique au lieu d'abandonner.
var ErrInvalidStoredConfig = errors.New("invalid stored configuration")

// Load construit la configuration sans base : cross-seed, environnement, options et défauts seulement.
func Load(args []string, lookupEnv func(string) (string, bool), defaultConfigDir string) (Config, error) {
	return LoadWith(args, lookupEnv, defaultConfigDir, nil)
}

// LoadWith construit la configuration. Priorité : ligne de commande > environnement > base > config.js de cross-seed
// > défauts. defaultConfigDir sert quand ni --config-dir ni CONFIG_DIR ne sont fournis ; openStored ouvre la base
// (nil : aucune couche stockée). Les erreurs ne contiennent aucun secret.
func LoadWith(args []string, lookupEnv func(string) (string, bool), defaultConfigDir string,
	openStored func(dbPath string) (StoredReader, io.Closer, error),
) (Config, error) {
	options, err := parseCommandLine(args)
	if err != nil {
		return Config{}, err
	}
	environment, err := resolveLoadEnvironment(options, lookupEnv, defaultConfigDir)
	if err != nil {
		return Config{}, err
	}
	layers, err := loadLayers(options, environment, openStored)
	if err != nil {
		return Config{}, err
	}
	loadedConfig, err := buildConfig(layers.rawFile)
	if err != nil {
		return Config{}, err
	}
	layers.describe(&loadedConfig, environment)
	if err := finishConfig(&loadedConfig, layers, options, environment.lookup); err != nil {
		return Config{}, err
	}
	return loadedConfig, nil
}

// loadEnvironment est ce que fixent la ligne de commande et l'environnement avant toute lecture de la base.
type loadEnvironment struct {
	configDir        string
	lookup           func(string) (string, bool)
	workingDirDotEnv bool
	secretKey        []byte
	dbPath           string
}

func resolveLoadEnvironment(options commandLine, lookupEnv func(string) (string, bool), defaultConfigDir string) (loadEnvironment, error) {
	configDir, err := resolveConfigDir(options, lookupEnv, defaultConfigDir)
	if err != nil {
		return loadEnvironment{}, err
	}
	lookup, workingDirDotEnv, err := loadDotEnvLookup(configDir, lookupEnv)
	if err != nil {
		return loadEnvironment{}, err
	}
	secretKey, err := readSecretKey(lookup)
	if err != nil {
		return loadEnvironment{}, err
	}
	dbPath := defaultDBPath
	if options.set["db-path"] {
		dbPath = options.dbPath
	}
	if err := validateDBPath(dbPath); err != nil {
		return loadEnvironment{}, err
	}
	return loadEnvironment{
		configDir: configDir, lookup: lookup, workingDirDotEnv: workingDirDotEnv, secretKey: secretKey, dbPath: dbPath,
	}, nil
}

// configLayers est la configuration brute empilée : base par-dessus cross-seed, avec le bilan des provenances.
type configLayers struct {
	rawFile       fileConfig
	crossSeed     crossSeedLayer
	lists         resolvedLists
	stored        map[string][]byte
	crossSeedKeys []string
	daemon        *CrossSeedDaemon
}

// applyStoredLayer pose les réglages puis les listes de la base sur la configuration brute.
func applyStoredLayer(layers *configLayers, records storedRecords, sealer *fieldSealer) error {
	if err := applyStoredSettings(&layers.rawFile, records.settings, sealer); err != nil {
		return err
	}
	var err error
	layers.lists, err = applyStoredLists(&layers.rawFile, layers.crossSeed.upstreamLists(), records.overrides, sealer)
	return err
}

func loadLayers(options commandLine, environment loadEnvironment, openStored func(dbPath string) (StoredReader, io.Closer, error)) (configLayers, error) {
	records, err := readStored(openStored, ResolveDBPath(Config{ConfigDir: environment.configDir, DBPath: environment.dbPath}))
	if err != nil {
		return configLayers{}, err
	}
	crossSeed, err := importCrossSeed(options, environment.lookup)
	if err != nil {
		return configLayers{}, err
	}
	sealer, err := NewSecretSealer(environment.secretKey)
	if err != nil {
		return configLayers{}, err
	}
	layers := configLayers{crossSeed: crossSeed, stored: records.settings}
	if err := applyStoredLayer(&layers, records, sealer); err != nil {
		return configLayers{}, fmt.Errorf("%w: %w", ErrInvalidStoredConfig, err)
	}
	layers.crossSeedKeys = mergeCrossSeedScalars(&layers.rawFile, crossSeed.imported)
	if layers.daemon, err = crossSeedDaemonOf(layers.rawFile.CrossSeedURL, layers.rawFile.CrossSeedAPIKey, crossSeed.imported); err != nil {
		return configLayers{}, err
	}
	layers.crossSeedKeys = append(layers.crossSeedKeys, importedDaemonKeys(layers.rawFile, crossSeed.imported)...)
	return layers, nil
}

// describe reporte dans la configuration ce qui ne vient pas des analyseurs : dossier, base, cross-seed, orphelines.
func (layers configLayers) describe(target *Config, environment loadEnvironment) {
	target.ConfigDir, target.WorkingDirDotEnv = environment.configDir, environment.workingDirDotEnv
	target.DBPath, target.SecretKey = environment.dbPath, environment.secretKey
	target.CrossSeed, target.CrossSeedImport = layers.daemon, layers.crossSeed.status
	target.OrphanOverrides, target.UpstreamElements = layers.lists.orphans, layers.lists.upstream
}

// finishConfig applique défauts, environnement et options, normalise, date les provenances puis valide.
func finishConfig(target *Config, layers configLayers, options commandLine, lookup func(string) (string, bool)) error {
	applyDefaults(target)
	applyOverrides(target, options, lookup)
	var err error
	if target.CrossSeedMode, err = crossseed.NormalizeMode(target.CrossSeedMode); err != nil {
		return err
	}
	if target.SeedTags, err = normalizeSeedTags(target.SeedTags); err != nil {
		return err
	}
	if err := applyPartialCapOverride(target, lookup); err != nil {
		return err
	}
	if err := resolveLanguage(target, layers.rawFile.Language, options, lookup); err != nil {
		return err
	}
	sources := originSources{stored: layers.stored, crossSeedKeys: layers.crossSeedKeys, options: options, lookup: lookup}
	target.Origins = slices.Concat(settingOrigins(sources), layers.lists.origins)
	return validate(*target)
}

func parseCommandLine(args []string) (commandLine, error) {
	options := commandLine{set: map[string]bool{}}
	flagSet := flag.NewFlagSet("necromanciarr", flag.ContinueOnError)
	flagSet.SetOutput(io.Discard)
	flagSet.StringVar(&options.listen, "listen", "", "listen address")
	flagSet.StringVar(&options.libraryAPI, "library-api", "", "library provider base url")
	flagSet.StringVar(&options.configDir, "config-dir", "", "configuration directory")
	flagSet.StringVar(&options.dbPath, "db-path", "", "sqlite database path")
	flagSet.StringVar(&options.crossSeedConfig, "cross-seed-config", "", "cross-seed config.js path")
	flagSet.StringVar(&options.crossSeedMode, "cross-seed-mode", "", "cross-seed mode: auto, delegate, native or off")
	flagSet.StringVar(&options.language, "language", "", "display language: fr or en")
	flagSet.Int64Var(&options.readBytesPerSecond, "read-bytes-per-second", 0, "read rate limit")
	flagSet.StringVar(&options.verifyMode, "verify-mode", "", "verification mode: full or fast")
	if err := flagSet.Parse(args); err != nil {
		return commandLine{}, fmt.Errorf("%w: %w", ErrUsage, err)
	}
	if flagSet.NArg() > 0 {
		return commandLine{}, fmt.Errorf("%w: unexpected argument", ErrUsage)
	}
	flagSet.Visit(func(visited *flag.Flag) { options.set[visited.Name] = true })
	return options, nil
}

func explicitConfigDir(options commandLine, lookupEnv func(string) (string, bool)) string {
	if options.set["config-dir"] {
		return options.configDir
	}
	environmentDir, _ := lookupEnv(envConfigDir)
	return environmentDir
}

func resolveConfigDir(options commandLine, lookupEnv func(string) (string, bool), defaultConfigDir string) (string, error) {
	explicitDir := explicitConfigDir(options, lookupEnv)
	if explicitDir == "" {
		if defaultConfigDir == "" {
			return "", errors.New("config dir unknown: set --config-dir or " + envConfigDir)
		}
		return defaultConfigDir, nil
	}
	info, err := os.Stat(explicitDir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("config dir %q does not exist or is not a directory", explicitDir)
	}
	return explicitDir, nil
}

func buildConfig(rawFile fileConfig) (Config, error) {
	loadedConfig := Config{
		ListenAddr:               rawFile.Listen,
		ReadBytesPerSecond:       rawFile.ReadBytesPerSecond,
		TieBreakReadBytes:        rawFile.TieBreakReadBytes,
		VerifyMode:               rawFile.VerifyMode,
		LibraryAPI:               rawFile.LibraryAPI,
		LibraryProviderToken:     rawFile.LibraryToken,
		LibraryRoots:             rawFile.LibraryRoots,
		PathRules:                rawFile.PathMappings,
		LinkDirs:                 rawFile.LinkDirs,
		LinkType:                 rawFile.LinkType,
		SkipRecheck:              rawFile.SkipRecheck == nil || *rawFile.SkipRecheck,
		LinkCategory:             rawFile.LinkCategory,
		CrossSeedMode:            rawFile.CrossSeedMode,
		SeedTags:                 rawFile.SeedTags,
		PartialMaxMissingPercent: defaultPartialMaxMissingPercent,
	}
	if rawFile.PartialMaxMissingPercent != nil {
		loadedConfig.PartialMaxMissingPercent = *rawFile.PartialMaxMissingPercent
	}
	var err error
	if loadedConfig.PublicURL, err = normalizePublicURL(rawFile.PublicURL); err != nil {
		return Config{}, err
	}
	if loadedConfig.Dedupe, err = parseDedupe(rawFile.Dedupe); err != nil {
		return Config{}, err
	}
	if loadedConfig.FSProviders, err = parseFSProviders(rawFile.FSProviders); err != nil {
		return Config{}, err
	}
	if loadedConfig.TorrentClients, err = parseTorrentClients(rawFile.TorrentClients); err != nil {
		return Config{}, err
	}
	return withSources(loadedConfig, rawFile)
}

// withSources ajoute les indexeurs Torznab, Prowlarr, l'ordre des sources et les annonces des trackers.
func withSources(loadedConfig Config, rawFile fileConfig) (Config, error) {
	var err error
	if loadedConfig.Torznab, err = parseTorznab(rawFile.Torznab); err != nil {
		return Config{}, err
	}
	if err = parseProwlarr(rawFile.Prowlarr); err != nil {
		return Config{}, err
	}
	loadedConfig.Prowlarr = rawFile.Prowlarr
	if loadedConfig.SourceOrder, err = resolveSourceOrder(rawFile.SourceOrder, loadedConfig.Torznab); err != nil {
		return Config{}, err
	}
	if loadedConfig.Trackers, err = parseTrackers(rawFile.Trackers); err != nil {
		return Config{}, err
	}
	return loadedConfig, nil
}

func parseTorrentClients(rawClients []string) ([]TorrentClient, error) {
	var clients []TorrentClient
	for clientIndex, rawClient := range rawClients {
		client, err := ParseTorrentClient(rawClient)
		if err != nil {
			return nil, fmt.Errorf("torrentClients[%d]: %w", clientIndex, err)
		}
		clients = append(clients, client)
	}
	return clients, nil
}

func parseDedupe(rawDedupe fileDedupe) (Dedupe, error) {
	parsed := Dedupe{
		TorrentRoots:     rawDedupe.TorrentRoots,
		Kinds:            rawDedupe.Kinds,
		RelativeSymlinks: rawDedupe.RelativeSymlinks == nil || *rawDedupe.RelativeSymlinks,
		MinFileAge:       defaultDedupeMinFileAge,
		RecheckAfter:     rawDedupe.RecheckAfter == nil || *rawDedupe.RecheckAfter,
	}
	var verifyErr error
	if parsed.Verify, verifyErr = parseDedupeVerify(rawDedupe.Verify); verifyErr != nil {
		return Dedupe{}, verifyErr
	}
	if len(parsed.Kinds) == 0 {
		parsed.Kinds = []string{"symlink"}
	}
	for kindIndex, kind := range parsed.Kinds {
		if !slices.Contains(dedupeLinkKinds, kind) {
			return Dedupe{}, fmt.Errorf("dedupe.kinds[%d]: unknown link kind %q (allowed: %v)", kindIndex, kind, dedupeLinkKinds)
		}
	}
	if rawDedupe.MinFileAge != "" {
		minFileAge, err := time.ParseDuration(rawDedupe.MinFileAge)
		if err != nil || minFileAge < 0 {
			return Dedupe{}, fmt.Errorf("dedupe.minFileAge: %q is not a non-negative Go duration", rawDedupe.MinFileAge)
		}
		parsed.MinFileAge = minFileAge
	}
	return parsed, nil
}

func applyDefaults(target *Config) {
	if target.ListenAddr == "" {
		target.ListenAddr = defaultListenAddr
	}
	if target.DBPath == "" {
		target.DBPath = defaultDBPath
	}
	if target.ReadBytesPerSecond == 0 {
		target.ReadBytesPerSecond = defaultReadBytesPerSecond
	}
	if target.TieBreakReadBytes == 0 {
		target.TieBreakReadBytes = defaultTieBreakReadBytes
	}
	if target.VerifyMode == "" {
		target.VerifyMode = VerifyModeFast
	}
	if target.CrossSeedMode == "" {
		target.CrossSeedMode = crossseed.ModeAuto
	}
	if target.LinkType == "" {
		target.LinkType = defaultLinkType
	}
}

// applyOverrides applique l'environnement puis la ligne de commande par-dessus la base ; les jetons ne viennent que de l'environnement.
func applyOverrides(target *Config, options commandLine, lookup func(string) (string, bool)) {
	if value, found := lookup(envLibraryAPI); found && value != "" {
		target.LibraryAPI = value
	}
	if value, found := lookup(envCrossSeedMode); found && value != "" {
		target.CrossSeedMode = value
	}
	if options.set["cross-seed-mode"] {
		target.CrossSeedMode = options.crossSeedMode
	}
	if value, found := lookup(envSeedCategory); found && value != "" {
		target.LinkCategory = strings.TrimSpace(value)
	}
	if value, found := lookup(envSeedTags); found && value != "" {
		target.SeedTags = strings.Split(value, ",")
	}
	target.AuthToken, _ = lookup(envAuthToken)
	if value, found := lookup(envLibraryProviderToken); found && value != "" {
		target.LibraryProviderToken = value
	}
	if value, found := lookup(envListen); found && value != "" {
		target.ListenAddr = value
	}
	if options.set["listen"] {
		target.ListenAddr = options.listen
	}
	if options.set["library-api"] {
		target.LibraryAPI = options.libraryAPI
	}
	if options.set["db-path"] {
		target.DBPath = options.dbPath
	}
	if options.set["read-bytes-per-second"] {
		target.ReadBytesPerSecond = options.readBytesPerSecond
	}
	if options.set["verify-mode"] {
		target.VerifyMode = options.verifyMode
	}
}

// validate contrôle la configuration partagée par tout le CLI ; l'exigence de jeton liée à l'écoute est
// dans ValidateServe. Un jeton fourni doit toujours avoir la longueur minimale.
func validate(loadedConfig Config) error {
	if loadedConfig.ReadBytesPerSecond <= 0 {
		return errors.New("readBytesPerSecond must be positive")
	}
	if loadedConfig.TieBreakReadBytes <= 0 {
		return errors.New("tieBreakReadBytes must be positive")
	}
	if !slices.Contains(VerifyModes(), loadedConfig.VerifyMode) {
		return fmt.Errorf("verifyMode must be one of %s", strings.Join(VerifyModes(), ", "))
	}
	if err := validatePartialCap(loadedConfig.PartialMaxMissingPercent); err != nil {
		return err
	}
	if loadedConfig.LibraryAPI != "" {
		if _, err := parseHTTPURL(loadedConfig.LibraryAPI); err != nil {
			return errors.New("libraryApi must be an http(s) url without fragment")
		}
	}
	if !slices.Contains(dedupeLinkKinds, loadedConfig.LinkType) {
		return fmt.Errorf("linkType: unknown link kind (allowed: %v)", dedupeLinkKinds)
	}
	if err := validateDBPath(loadedConfig.DBPath); err != nil {
		return err
	}
	if err := validateLocations(loadedConfig, filesystemProviderTypes); err != nil {
		return err
	}
	if err := validateDedupeRoots(loadedConfig); err != nil {
		return err
	}
	if err := validateLinkDirs(loadedConfig); err != nil {
		return err
	}
	if loadedConfig.AuthToken != "" && len(loadedConfig.AuthToken) < MinAuthTokenLength {
		return fmt.Errorf("%s must be at least %d characters (generate one with necromanciarr api-key)",
			envAuthToken, MinAuthTokenLength)
	}
	if len(loadedConfig.Torznab) > 0 && loadedConfig.SecretKey == nil {
		return ErrSecretKeyRequired
	}
	return nil
}

// ValidateServe vérifie ce que seule l'écoute exige : hors boucle locale, un jeton, sans quoi l'interface serait
// ouverte au réseau sans authentification. Appelée par serve et web.Run.
func ValidateServe(loadedConfig Config) error {
	if loadedConfig.AuthToken == "" && !isLoopbackAddress(loadedConfig.ListenAddr) {
		return fmt.Errorf("listen %q is not loopback: set %s (at least %d characters, generate one with "+
			"necromanciarr api-key)", loadedConfig.ListenAddr, envAuthToken, MinAuthTokenLength)
	}
	return nil
}

// validateDedupeRoots : une racine torrent qui contient la bibliothèque, ou y est contenue, ferait proposer des liens
// remplaçant des fichiers de la bibliothèque elle-même.
func validateDedupeRoots(loadedConfig Config) error {
	for torrentIndex, torrentRoot := range loadedConfig.Dedupe.TorrentRoots {
		for libraryIndex, libraryRoot := range loadedConfig.LibraryRoots {
			if PathsOverlap(torrentRoot, libraryRoot) {
				return fmt.Errorf("dedupe.torrentRoots[%d] %q overlaps libraryRoots[%d] %q", torrentIndex, torrentRoot,
					libraryIndex, libraryRoot)
			}
		}
	}
	return nil
}

// validateLinkDirs : un dossier de liens dans la bibliothèque (ou qui la contient) ferait écrire liens et annexes
// au milieu des fichiers de la bibliothèque. Contrôle lexical ; l'étape Link refait le contrôle sur chemins résolus.
func validateLinkDirs(loadedConfig Config) error {
	for linkIndex, linkDir := range loadedConfig.LinkDirs {
		for libraryIndex, libraryRoot := range loadedConfig.LibraryRoots {
			if PathsOverlap(linkDir, libraryRoot) {
				return fmt.Errorf("linkDirs[%d] %q overlaps libraryRoots[%d] %q", linkIndex, linkDir, libraryIndex, libraryRoot)
			}
		}
	}
	return nil
}

// PathsOverlap dit si deux racines sont sur le même volume et égales, ou si l'une contient l'autre, segment par
// segment (« /data/tv » ne contient pas « /data/tvshows »). Chaque argument est lu comme une fsys.Location (chemin
// local ou sftp://<fournisseur>/…) : deux volumes différents ne se recouvrent jamais. Un texte qui n'est pas une
// Location (chemin relatif, « .. ») est comparé comme un chemin local, lexicalement et en respectant la casse.
func PathsOverlap(firstPath, secondPath string) bool {
	first, firstErr := fsys.ParseLocation(firstPath)
	second, secondErr := fsys.ParseLocation(secondPath)
	if firstErr == nil && secondErr == nil {
		return first.Overlaps(second)
	}
	return contains(firstPath, secondPath) || contains(secondPath, firstPath)
}

func contains(parentPath, childPath string) bool {
	relative, err := filepath.Rel(filepath.Clean(parentPath), filepath.Clean(childPath))
	return err == nil && (relative == "." || filepath.IsLocal(relative))
}

func isLoopbackAddress(listenAddr string) bool {
	host, _, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	parsedIP := net.ParseIP(host)
	return parsedIP != nil && parsedIP.IsLoopback()
}

// RedactedJSON sérialise la configuration effective, identifiants masqués (jetons exclus), pour `config check`.
func (loadedConfig Config) RedactedJSON() ([]byte, error) {
	return json.MarshalIndent(loadedConfig, "", "  ")
}

type plainConfig Config

// redacted renvoie une copie sans secret : jetons, identifiants et valeurs sensibles des URLs masqués.
func (loadedConfig Config) redacted() plainConfig {
	redactedCopy := loadedConfig
	redactedCopy.LibraryAPI = redactURL(loadedConfig.LibraryAPI)
	redactedCopy.Prowlarr = redactedEndpoint(loadedConfig.Prowlarr)
	redactedCopy.FSProviders = slices.Clone(loadedConfig.FSProviders)
	for providerIndex := range redactedCopy.FSProviders {
		redactedCopy.FSProviders[providerIndex] = FSProvider(redactedCopy.FSProviders[providerIndex].redacted())
	}
	if redactedCopy.AuthToken != "" {
		redactedCopy.AuthToken = redactedSecret
	}
	if redactedCopy.LibraryProviderToken != "" {
		redactedCopy.LibraryProviderToken = redactedSecret
	}
	redactedCopy.SecretKey = nil
	redactedCopy.UpstreamElements = nil
	return plainConfig(redactedCopy)
}

// MarshalJSON masque les secrets : toute sérialisation est destinée à l'affichage.
func (loadedConfig Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(loadedConfig.redacted())
}

// String masque identifiants d'URL et jetons pour %v et %+v.
func (loadedConfig Config) String() string {
	return fmt.Sprintf("%+v", loadedConfig.redacted())
}

// GoString masque les secrets pour %#v.
func (loadedConfig Config) GoString() string {
	return loadedConfig.String()
}

// LogValue masque les secrets dans les journaux slog.
func (loadedConfig Config) LogValue() slog.Value {
	return slog.StringValue(loadedConfig.String())
}
