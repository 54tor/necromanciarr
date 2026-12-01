package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
)

const (
	redactedMark        = "***"
	apiKeyQueryParam    = "apikey"
	typeQbittorrent     = "qbittorrent"
	readOnlyModifier    = "readonly:"
	errInvalidURLFormat = "%s: invalid url (expected http(s)://host[:port])"
)

// TorrentClient décrit un client torrent ; BaseURL ne contient plus les identifiants.
type TorrentClient struct {
	Type     string
	ReadOnly bool
	BaseURL  string
	User     string
	Password string
}

func splitUserInfo(parsedURL *url.URL) (user, password string) {
	password, _ = parsedURL.User.Password()
	return parsedURL.User.Username(), password
}

// baseURLOf reconstruit l'URL à partir du schéma, de l'hôte et du chemin seulement : rien de secret ne peut y rester.
func baseURLOf(parsedURL *url.URL) string {
	return (&url.URL{Scheme: parsedURL.Scheme, Host: parsedURL.Host, Path: parsedURL.Path, RawPath: parsedURL.RawPath}).String()
}

// ParseTorrentClient lit `type[:readonly]:http://user:pass@hote:port` ; seul qbittorrent existe en v1.
func ParseTorrentClient(raw string) (TorrentClient, error) {
	clientType, remainder, found := strings.Cut(raw, ":")
	if !found {
		return TorrentClient{}, errors.New("torrent client: missing type prefix (expected type:url)")
	}
	if clientType != typeQbittorrent {
		return TorrentClient{}, fmt.Errorf("torrent client: unknown type %q", clientType)
	}
	readOnly := strings.HasPrefix(remainder, readOnlyModifier)
	remainder = strings.TrimPrefix(remainder, readOnlyModifier)
	parsedURL, err := parseHTTPURL(remainder)
	if err != nil {
		return TorrentClient{}, fmt.Errorf(errInvalidURLFormat, "torrent client "+clientType)
	}
	if parsedURL.RawQuery != "" {
		return TorrentClient{}, errors.New("torrent client: query parameters are not supported")
	}
	user, password := splitUserInfo(parsedURL)
	return TorrentClient{Type: clientType, ReadOnly: readOnly, BaseURL: baseURLOf(parsedURL), User: user, Password: password}, nil
}

func parseHTTPURL(raw string) (*url.URL, error) {
	parsedURL, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("unparsable url")
	}
	if (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return nil, errors.New("not an http(s) url")
	}
	if strings.Contains(raw, "#") {
		return nil, errors.New("fragment not allowed")
	}
	// Un « @ » brut après l'hôte trahit un mot de passe non encodé contenant « / » ou « ? » : url.Parse en aurait
	// fait un morceau d'hôte ou de chemin, affiché ensuite en clair. Un %40 encodé dans le chemin reste permis.
	if strings.Contains(parsedURL.EscapedPath()+parsedURL.RawQuery, "@") {
		return nil, errors.New("unescaped userinfo")
	}
	return parsedURL, nil
}

// redacted renvoie une copie dont le mot de passe est masqué.
func (client TorrentClient) redacted() TorrentClient {
	client.BaseURL = redactProxyKey(client.BaseURL)
	if client.Password != "" {
		client.Password = redactedMark
	}
	return client
}

type (
	plainTorrentClient TorrentClient
	jsonTorrentClient  struct {
		Type     string `json:"type"`
		ReadOnly bool   `json:"readOnly"`
		BaseURL  string `json:"baseUrl"`
		User     string `json:"user"`
		Password string `json:"password"`
	}
)

// String masque le mot de passe pour %v, %+v et %s.
func (client TorrentClient) String() string {
	return fmt.Sprintf("%+v", plainTorrentClient(client.redacted()))
}

// GoString masque le mot de passe pour %#v.
func (client TorrentClient) GoString() string { return client.String() }

// LogValue masque le mot de passe dans les journaux slog.
func (client TorrentClient) LogValue() slog.Value { return slog.StringValue(client.String()) }

// MarshalJSON masque le mot de passe : toute sérialisation est destinée à l'affichage.
func (client TorrentClient) MarshalJSON() ([]byte, error) {
	return json.Marshal(jsonTorrentClient(client.redacted()))
}

// redactProxyKey masque le segment qui suit /proxy/ : le proxy de qui authentifie par cette clé dans le chemin.
func redactProxyKey(baseURL string) string {
	start, end, found := proxyKeyBounds(baseURL)
	if !found {
		return baseURL
	}
	return baseURL[:start] + redactedMark + baseURL[end:]
}

// redactURL masque le mot de passe d'userinfo et les valeurs de requête qui ressemblent à un secret ;
// une chaîne illisible est masquée en entier.
func redactURL(rawURL string) string {
	if rawURL == "" {
		return rawURL
	}
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return redactedMark
	}
	if _, hasPassword := parsedURL.User.Password(); hasPassword {
		parsedURL.User = url.UserPassword(parsedURL.User.Username(), redactedMark)
	}
	query := parsedURL.Query()
	for parameterName := range query {
		if looksLikeSecretName(parameterName) {
			query.Set(parameterName, redactedMark)
		}
	}
	parsedURL.RawQuery = query.Encode()
	return parsedURL.String()
}

func looksLikeSecretName(parameterName string) bool {
	lowered := strings.ToLower(parameterName)
	for _, marker := range []string{"key", "token", "pass", "secret", "auth"} {
		if strings.Contains(lowered, marker) {
			return true
		}
	}
	return false
}
