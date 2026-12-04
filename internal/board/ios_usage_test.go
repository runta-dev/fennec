package board

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestIOSUsagePersistsOnAccountCloudBoard(t *testing.T) {
	account := Store{Home: t.TempDir(), Role: "cloud"}
	otherAccount := Store{Home: t.TempDir(), Role: "cloud"}
	checkCloudRead := func(store Store, want bool) {
		t.Helper()
		response := httptest.NewRecorder()
		store.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://board.fennec"+IOSUsagePath, nil))
		var usage map[string]bool
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &usage) != nil {
			t.Fatalf("read usage: %d %s", response.Code, response.Body.String())
		}
		if used, known := usage["used"]; !known || used != want {
			t.Fatalf("usage = %v, want used=%t", usage, want)
		}
	}
	checkCloudRead(account, false)
	for range 2 {
		var output bytes.Buffer
		if err := Call(account.Home, http.MethodPost, IOSUsagePath, nil, &output); err != nil {
			t.Fatal(err)
		}
	}
	checkCloudRead(Store{Home: account.Home, Role: "cloud"}, true)
	checkCloudRead(otherAccount, false)
}

func TestIOSUsageRecognizesLegacyPushDeviceAndSurvivesRemoval(t *testing.T) {
	store := Store{Home: t.TempDir(), Role: "cloud"}
	if err := store.writePushDevices([]PushDevice{{Device: "phone", Handle: testHandle}}); err != nil {
		t.Fatal(err)
	}
	checkUsed := func() {
		t.Helper()
		var output bytes.Buffer
		if err := Call(store.Home, http.MethodGet, IOSUsagePath, nil, &output); err != nil {
			t.Fatal(err)
		}
		if output.String() != "{\"used\":true}\n" {
			t.Fatalf("usage = %s", output.String())
		}
	}
	checkUsed()
	if _, err := os.Stat(store.iosUsagePath()); !os.IsNotExist(err) {
		t.Fatalf("GET modified marker state: %v", err)
	}
	if err := store.RemovePushDevice("phone"); err != nil {
		t.Fatal(err)
	}
	checkUsed()
}

func TestIOSUsageIsUnavailableOnLocalReplica(t *testing.T) {
	store := Store{Home: t.TempDir(), Role: "local", Namespace: "account"}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := httptest.NewRecorder()
		store.Handler().ServeHTTP(response, httptest.NewRequest(method, "http://board.fennec"+IOSUsagePath, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", method, response.Code)
		}
	}
}
