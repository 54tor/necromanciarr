package doctor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"necromanciarr/internal/config"
)

const arrPingTimeout = 30 * time.Second

// ErrArrAccessDenied signale une instance Radarr ou Sonarr qui refuse la clé d'API.
var ErrArrAccessDenied = errors.New("arr: access denied")

type arrPinger struct {
	service config.ArrService
	client  *http.Client
}

func (pinger arrPinger) Ping(ctx context.Context) error {
	endpoint := "/api/v3/system/status"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(pinger.service.BaseURL, "/")+endpoint, nil)
	if err != nil {
		return fmt.Errorf("arr %s: build request: %w", endpoint, errors.Unwrap(err))
	}
	request.Header.Set("X-Api-Key", pinger.service.APIKey)
	if pinger.service.User != "" {
		request.SetBasicAuth(pinger.service.User, pinger.service.Password)
	}
	response, err := pinger.client.Do(request)
	if err != nil {
		return fmt.Errorf("arr %s: request failed: %w", endpoint, errors.Unwrap(err))
	}
	defer func() { _ = response.Body.Close() }()
	switch {
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return fmt.Errorf("arr %s: %w (HTTP %d)", endpoint, ErrArrAccessDenied, response.StatusCode)
	case response.StatusCode != http.StatusOK:
		return fmt.Errorf("arr %s: unexpected status %d", endpoint, response.StatusCode)
	}
	return nil
}
