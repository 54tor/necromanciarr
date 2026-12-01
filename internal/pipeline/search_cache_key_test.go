package pipeline

import (
	"encoding/json"
	"strings"
	"testing"

	"necromanciarr/internal/libraryprovider"
)

func TestSearchCacheKeyEncodingCarriesTheKeyVersionFirst(t *testing.T) {
	encoded, err := json.Marshal(providerSearchKey{Version: searchCacheKeyVersion, Provider: "p", Query: libraryprovider.Query{}})
	if err != nil {
		t.Fatal(err)
	}
	valeurAttendue := `{"version":2,"provider":"p"`
	if valeurObtenue := string(encoded); !strings.HasPrefix(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue %s, valeurAttendue prefix %s", valeurObtenue, valeurAttendue)
	}
}
