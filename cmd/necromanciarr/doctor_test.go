package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"necromanciarr/internal/config"
	"necromanciarr/internal/config/configtest"
	"necromanciarr/internal/doctor"
)

type failingTorrentClient struct{ err error }

func (client failingTorrentClient) Version(context.Context) (string, error) { return "", client.err }

func (client failingTorrentClient) CountTorrents(context.Context) (int, bool, error) {
	return 0, false, client.err
}

func writeDoctorConfig(t *testing.T, content string) string {
	t.Helper()
	configDir := t.TempDir()
	configtest.WriteDatabase(t, filepath.Join(configDir, testDatabaseName), content)
	return configDir
}

func libraryWithMedia(t *testing.T) string {
	t.Helper()
	libraryRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(libraryRoot, "film.mkv"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return libraryRoot
}

func TestCli_doctorExitCodes(t *testing.T) {
	healthyDir := writeDoctorConfig(t, `{"libraryRoots": [`+quote(libraryWithMedia(t))+`]}`)
	failingDir := writeDoctorConfig(t, `{"libraryRoots": ["/home/u/absent-library"]}`)
	testCases := []struct {
		name             string
		configDir        string
		expectedExitCode int
		expectedMark     string
	}{
		{"healthy", healthyDir, 0, "✓ Library roots"},
		{"failing", failingDir, 1, "✗ Library roots"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			gotValue := run([]string{"doctor", "--language", "en", "--config-dir", testCase.configDir, "--check", "library-roots"}, &stdout, &stderr)

			if gotValue != testCase.expectedExitCode || !strings.Contains(stdout.String(), testCase.expectedMark) {
				t.Fatalf("exit %d, stdout %q, stderr %q", gotValue, stdout.String(), stderr.String())
			}
		})
	}
}

func quote(text string) string {
	encoded, _ := json.Marshal(text)
	return string(encoded)
}

func TestCli_unknownCheckIsUsageError(t *testing.T) {
	configDir := writeDoctorConfig(t, `{}`)
	var stdout, stderr bytes.Buffer

	gotValue := run([]string{"doctor", "--config-dir", configDir, "--check", "nope"}, &stdout, &stderr)

	if gotValue != usageExitCode || !strings.Contains(stderr.String(), "library-roots") || !strings.Contains(stderr.String(), `"nope"`) {
		t.Fatalf("exit %d, stderr %q", gotValue, stderr.String())
	}
}

func TestCli_jsonOutputIsStableAndRedacted(t *testing.T) {
	configDir := writeDoctorConfig(t, `{"torrentClients": ["qbittorrent:http://alice:CLIENTSECRETKEY@example.com:8080"]}`)
	doctorDeps = doctor.Deps{NewTorrentClient: func(config.TorrentClient) (doctor.TorrentClient, error) {
		return failingTorrentClient{err: errors.New("request to http://example.com/x?apikey=CLIENTSECRETKEY failed, key CLIENTSECRETKEY")}, nil
	}}
	t.Cleanup(func() { doctorDeps = doctor.Deps{} })
	var stdout, stderr bytes.Buffer

	exitCode := run([]string{"doctor", "--json", "--config-dir", configDir, "--check", doctor.IDQbittorrent, "--check=config"}, &stdout, &stderr)

	if exitCode != 1 || strings.Contains(stdout.String(), "CLIENTSECRETKEY") {
		t.Fatalf("exit %d, stdout %q", exitCode, stdout.String())
	}
	var decoded struct {
		Worst  string `json:"worst"`
		Checks []map[string]any
	}
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	expectedKeys := []string{"detail", "durationMs", "id", "status", "title"}
	if decoded.Worst != "fail" || len(decoded.Checks) != 2 {
		t.Fatalf("gotValue %+v", decoded)
	}
	for _, check := range decoded.Checks {
		for _, expectedKey := range expectedKeys {
			if _, present := check[expectedKey]; !present {
				t.Fatalf("key %q missing in %v", expectedKey, check)
			}
		}
	}
}

func TestCli_invalidConfigReportsFailedConfigCheck(t *testing.T) {
	configDir := writeDoctorConfig(t, `{"bogus": 1}`)
	var stdout, stderr bytes.Buffer

	exitCode := run([]string{"doctor", "--config-dir", configDir}, &stdout, &stderr)

	if exitCode != 1 || !strings.Contains(stdout.String(), "✗ Configuration") {
		t.Fatalf("exit %d, stdout %q", exitCode, stdout.String())
	}
}

func TestCli_doctorUnknownFlagStaysAUsageErrorWithoutConfigCheck(t *testing.T) {
	configDir := writeDoctorConfig(t, `{}`)
	var stdout, stderr bytes.Buffer
	valeurAttendue := usageExitCode

	valeurObtenue := run([]string{"doctor", "--config-dir", configDir, "--unknown-flag"}, &stdout, &stderr)

	if valeurObtenue != valeurAttendue || strings.Contains(stdout.String(), "Configuration") {
		t.Fatalf("valeurObtenue exit %d stdout %q, valeurAttendue %d sans check de configuration", valeurObtenue, stdout.String(), valeurAttendue)
	}
}

func TestCli_checkWithInvalidConfigReturnsConfigFailure(t *testing.T) {
	configDir := writeDoctorConfig(t, `{"bogus": 1}`)
	var stdout, stderr bytes.Buffer

	exitCode := run([]string{"doctor", "--config-dir", configDir, "--check", "library-roots"}, &stdout, &stderr)

	if exitCode != 1 || !strings.Contains(stdout.String(), "✗ Configuration") {
		t.Fatalf("exit %d, stdout %q, stderr %q", exitCode, stdout.String(), stderr.String())
	}
}
