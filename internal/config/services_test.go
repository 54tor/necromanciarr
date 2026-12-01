package config

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestParseTorrentClient_readsTypeReadonlyAndCredentials(t *testing.T) {
	expectedValue := TorrentClient{Type: "qbittorrent", ReadOnly: true, BaseURL: "http://example.com:8080", User: "alice", Password: "p@ss"}

	gotValue, err := ParseTorrentClient("qbittorrent:readonly:http://alice:p%40ss@example.com:8080")
	if err != nil {
		t.Fatal(err)
	}

	if gotValue != expectedValue {
		t.Fatalf("gotValue %+v, expectedValue %+v", gotValue, expectedValue)
	}
}

func TestParseTorrentClient_rejectsUnknownType(t *testing.T) {
	_, err := ParseTorrentClient("transmission:http://example.com:9091")

	if err == nil || !strings.Contains(err.Error(), "unknown type") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseTorrentClient_rejectsMissingTypePrefix(t *testing.T) {
	if _, err := ParseTorrentClient("http://example.com:8080"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestServices_redactCredentialsEverywhere(t *testing.T) {
	client := TorrentClient{Type: "qbittorrent", BaseURL: "http://example.com", User: "alice", Password: "secret-client-pass"}
	for _, value := range []any{client} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			assertNoSecret(t, fmt.Sprintf(verb, value))
		}
		assertNoSecret(t, slog.AnyValue(value).Resolve().String())
	}
}

func assertNoSecret(t *testing.T, rendered string) {
	t.Helper()
	if strings.Contains(rendered, "secret-") {
		t.Errorf("leaked a secret: %s", rendered)
	}
}

func TestParseTorrentClient_acceptsEncodedAtInPathAndRefusesRawAt(t *testing.T) {
	if _, err := ParseTorrentClient("qbittorrent:http://example.com:7476/proxy/ke%40y"); err != nil {
		t.Fatalf("an encoded @ in the path must be accepted: %v", err)
	}
	for _, raw := range []string{"qbittorrent:http://example.com:7476/proxy/ke@y", "http://example.com:7878?apikey=k@y"} {
		if _, err := parseHTTPURL(strings.TrimPrefix(raw, "qbittorrent:")); err == nil {
			t.Fatalf("a raw @ after the host must be refused: %s", raw)
		}
	}
}
